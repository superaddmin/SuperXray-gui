package service

import (
	"crypto/ecdh"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/netip"
	"slices"
	"strings"
	"unicode"

	"github.com/xtls/xray-core/infra/conf"
)

// Validation errors also appear in import audit logs. Report only field names,
// indices and fixed descriptions, never include a submitted value or parse error.
func validateWireGuardSettings(raw string) (string, error) {
	var settings map[string]any
	if err := decodeInboundJSON(raw, &settings); err != nil || settings == nil {
		return "", errors.New("wireguard settings must be an object")
	}
	if err := wireGuardFieldNames(settings, "clients", "peers", "secretKey", "pubKey", "address", "mtu", "noKernelTun"); err != nil {
		return "", fmt.Errorf("wireguard server: %w", err)
	}
	if value, exists := settings["mtu"]; exists {
		if mtu, ok := jsonToInt64(value); !ok || mtu < 0 || mtu > math.MaxInt32 {
			return "", errors.New("wireguard mtu must be a non-negative 32-bit integer")
		}
	}
	if value, exists := settings["noKernelTun"]; exists {
		if _, ok := value.(bool); !ok {
			return "", errors.New("wireguard noKernelTun must be a boolean")
		}
	}
	if clients, exists := settings["clients"]; exists {
		list, ok := clients.([]any)
		if !ok || len(list) != 0 {
			return "", errors.New("wireguard uses peers instead of clients")
		}
		delete(settings, "clients")
	}
	serverKey, err := wireGuardKey(settings, "pubKey", true)
	if err != nil {
		return "", fmt.Errorf("wireguard server: %w", err)
	}
	if err := checkWireGuardKeyPair(settings, "secretKey", "pubKey", serverKey, true); err != nil {
		return "", fmt.Errorf("wireguard server: %w", err)
	}
	addresses, err := wireGuardAddresses(settings)
	if err != nil {
		return "", err
	}
	peers, ok := settings["peers"].([]any)
	if !ok || len(peers) == 0 {
		return "", errors.New("wireguard requires at least one peer")
	}
	keys := map[string]bool{settings["pubKey"].(string): true}
	emails := make(map[string]bool)
	var routes []wireGuardRoute
	for i, item := range peers {
		peer, ok := item.(map[string]any)
		if !ok {
			return "", fmt.Errorf("wireguard peers[%d] must be an object", i)
		}
		if err := validateWireGuardPeer(peer, keys, emails); err != nil {
			return "", fmt.Errorf("wireguard peers[%d]: %w", i, err)
		}
		allowed, ok := peer["allowedIPs"].([]any)
		if !ok || len(allowed) == 0 {
			return "", fmt.Errorf("wireguard peers[%d].allowedIPs must be a non-empty array", i)
		}
		for j, entry := range allowed {
			prefix, ok := wireGuardPrefix(entry)
			if !ok {
				return "", fmt.Errorf("wireguard peers[%d].allowedIPs[%d] must be an IP or CIDR", i, j)
			}
			if j == 0 && (!prefix.IsSingleIP() || !wireGuardPeerHost(prefix.Addr(), addresses, true)) {
				return "", fmt.Errorf("wireguard peers[%d].allowedIPs[0] must be a usable host address in the configured subnet", i)
			}
			if j > 0 && prefix.IsSingleIP() && !wireGuardPeerHost(prefix.Addr(), addresses, false) {
				return "", fmt.Errorf("wireguard peers[%d].allowedIPs[%d] is a reserved host address", i, j)
			}
			// Xray parses every allowed IP as a prefix, including bare host inputs.
			allowed[j] = prefix.Masked().String()
			routes = append(routes, wireGuardRoute{prefix, i, j})
		}
	}
	if err := checkWireGuardRoutes(routes); err != nil {
		return "", err
	}
	encoded, err := json.Marshal(settings)
	if err != nil {
		return "", errors.New("wireguard settings cannot be encoded")
	}
	return string(encoded), nil
}

// Go's struct decoder folds case, while the runtime projection reads exact
// map keys. Reject aliases so both paths select the same peers and credentials.
func wireGuardFieldNames(fields map[string]any, names ...string) error {
	for key := range fields {
		for _, name := range names {
			if key != name && strings.EqualFold(key, name) {
				return fmt.Errorf("use the exact field name %s", name)
			}
		}
	}
	return nil
}

func wireGuardKey(fields map[string]any, name string, required bool) ([]byte, error) {
	value, exists := fields[name]
	key, ok := value.(string)
	if !exists || (ok && strings.TrimSpace(key) == "") {
		if required {
			return nil, fmt.Errorf("%s is required", name)
		}
		delete(fields, name)
		return nil, nil
	}
	// Accept the same Base64, Base64URL and hex spellings as Xray, but
	// persist the padded standard encoding expected by subscription clients.
	parsed, err := conf.ParseWireGuardKey(strings.TrimSpace(key))
	if err != nil || len(parsed) != 64 {
		return nil, fmt.Errorf("invalid %s", name)
	}
	raw, err := hex.DecodeString(parsed)
	if err != nil || subtle.ConstantTimeCompare(raw, make([]byte, 32)) == 1 {
		return nil, fmt.Errorf("invalid %s", name)
	}
	fields[name] = base64.StdEncoding.EncodeToString(raw)
	return raw, nil
}

func checkWireGuardKeyPair(fields map[string]any, privateField, publicField string, public []byte, required bool) error {
	key, err := wireGuardKey(fields, privateField, required)
	if err != nil || key == nil {
		return err
	}
	private, err := ecdh.X25519().NewPrivateKey(key)
	if err != nil || subtle.ConstantTimeCompare(private.PublicKey().Bytes(), public) != 1 {
		return fmt.Errorf("%s does not match %s", publicField, privateField)
	}
	return nil
}

func validateWireGuardPeer(peer map[string]any, keys, emails map[string]bool) error {
	if err := wireGuardFieldNames(peer, "publicKey", "privateKey", "preSharedKey", "allowedIPs", "enable", "keepAlive", "subId", "email"); err != nil {
		return err
	}
	public, err := wireGuardKey(peer, "publicKey", true)
	if err != nil {
		return err
	}
	key := peer["publicKey"].(string)
	if keys[key] {
		return errors.New("publicKey duplicates a peer or the server")
	}
	keys[key] = true
	if _, err := wireGuardKey(peer, "preSharedKey", false); err != nil {
		return err
	}
	for _, name := range []string{"subId", "email"} {
		if value, exists := peer[name]; exists {
			text, ok := value.(string)
			if !ok {
				return fmt.Errorf("%s must be a string", name)
			}
			peer[name] = strings.TrimSpace(text)
		}
	}
	subID, _ := peer["subId"].(string)
	if subID == "." || subID == ".." || strings.ContainsAny(subID, "/\\?#%") ||
		strings.IndexFunc(subID, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return errors.New("subId must be a single URL path segment without whitespace, control characters, /, \\, ?, # or %")
	}
	if err := checkWireGuardKeyPair(peer, "privateKey", "publicKey", public, subID != ""); err != nil {
		return err
	}
	if email, _ := peer["email"].(string); email != "" {
		folded := strings.ToLower(email)
		if emails[folded] {
			return errors.New("duplicate email")
		}
		emails[folded] = true
	}
	if value, exists := peer["keepAlive"]; exists {
		if n, ok := jsonToInt64(value); !ok || n < 0 || n > 65535 {
			return errors.New("keepAlive must be an integer between 0 and 65535")
		}
	}
	if value, exists := peer["enable"]; exists {
		if _, ok := value.(bool); !ok {
			return errors.New("enable must be a boolean")
		}
	}
	return nil
}

func wireGuardPrefix(value any) (netip.Prefix, bool) {
	text, _ := value.(string)
	text = strings.TrimSpace(text)
	if addr, err := netip.ParseAddr(text); err == nil {
		return netip.PrefixFrom(addr, addr.BitLen()), addr.Zone() == "" && !addr.Is4In6()
	}
	prefix, err := netip.ParsePrefix(text)
	return prefix, err == nil && !prefix.Addr().Is4In6()
}

func wireGuardAddresses(settings map[string]any) ([]netip.Prefix, error) {
	value, exists := settings["address"]
	if !exists {
		// Reserve Xray's implicit interface hosts without creating an allocation
		// pool or adding an address field to a legacy configuration.
		return []netip.Prefix{
			netip.MustParsePrefix("10.0.0.1/32"),
			netip.MustParsePrefix("fd59:7153:2388:b5fd::1/128"),
		}, nil
	}
	list, ok := value.([]any)
	if !ok || len(list) == 0 || len(list) > 4 {
		return nil, errors.New("wireguard address must contain 1 to 4 IPs or CIDRs")
	}
	var addresses []netip.Prefix
	for i, item := range list {
		prefix, ok := wireGuardPrefix(item)
		if !ok || !wireGuardUsableHost(prefix.Addr(), prefix) {
			return nil, fmt.Errorf("wireguard address[%d] must be a usable interface IP or CIDR", i)
		}
		for _, prev := range addresses {
			if prefix.Overlaps(prev) {
				return nil, fmt.Errorf("wireguard address[%d] overlaps another address", i)
			}
		}
		list[i] = prefix.String()
		addresses = append(addresses, prefix)
	}
	return addresses, nil
}

func wireGuardUsableHost(addr netip.Addr, subnet netip.Prefix) bool {
	if addr.IsUnspecified() || addr.IsMulticast() {
		return false
	}
	// Both ends of a point-to-point link can be assigned manually.
	if subnet.Bits() >= addr.BitLen()-1 {
		return true
	}
	return addr != subnet.Masked().Addr() && (!addr.Is4() || subnet.Contains(addr.Next()))
}

func wireGuardPeerHost(addr netip.Addr, addresses []netip.Prefix, requirePool bool) bool {
	// A bare interface IP reserves the host without prescribing a pool.
	hasPool := false
	for _, server := range addresses {
		if addr == server.Addr() {
			return false
		}
		if !server.IsSingleIP() {
			hasPool = true
			if server.Contains(addr) {
				return wireGuardUsableHost(addr, server)
			}
		}
	}
	return (!requirePool || !hasPool) && !addr.IsUnspecified() && !addr.IsMulticast()
}

type wireGuardRoute struct {
	prefix netip.Prefix
	peer   int
	index  int
}

// Prefix.Compare orders by masked address and then length. Overlapping
// ranges therefore include an adjacent pair, even for large IPv6 networks.
func checkWireGuardRoutes(routes []wireGuardRoute) error {
	slices.SortFunc(routes, func(a, b wireGuardRoute) int { return a.prefix.Compare(b.prefix) })
	for i := 1; i < len(routes); i++ {
		a, b := routes[i-1], routes[i]
		if a.prefix.Overlaps(b.prefix) {
			return fmt.Errorf("wireguard peers[%d].allowedIPs[%d] overlaps peers[%d].allowedIPs[%d]", a.peer, a.index, b.peer, b.index)
		}
	}
	return nil
}
