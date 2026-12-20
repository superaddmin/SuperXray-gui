package sub

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/goccy/go-yaml"
)

// The opt-in test creates its own user and network namespaces. Neither client
// installs a default route, changes host DNS, or connects outside the fixture.
func TestRealXrayWireGuardLinuxClients(t *testing.T) {
	for _, name := range []string{"SUPERXRAY_TEST_XRAY_BINARY", "SUPERXRAY_TEST_WG_BINARY", "SUPERXRAY_TEST_MIHOMO_BINARY"} {
		if os.Getenv(name) == "" {
			t.Skipf("set %s to test native WireGuard and Mihomo", name)
		}
	}
	if os.Getenv("SUPERXRAY_WG_ISOLATED_CHILD") != "1" {
		executable, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(t.Context(), "unshare", "-Urnpf", "--mount-proc", executable,
			"-test.run=^TestRealXrayWireGuardLinuxClients$", "-test.v", "-test.timeout=3m")
		cmd.Env = append(os.Environ(), "SUPERXRAY_WG_ISOLATED_CHILD=1", "SUPERXRAY_TEST_WG_DURATION=")
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("isolated client test: %v", err)
		}
		return
	}
	interfaces, err := net.Interfaces()
	if err != nil || os.Getpid() != 1 || len(interfaces) != 1 || interfaces[0].Name != "lo" || interfaces[0].Flags&net.FlagUp != 0 {
		t.Fatal("expected a fresh network and PID namespace with only loopback")
	}
	wireGuardClientCommand(t, "", "ip", "link", "set", "lo", "up")
	exerciseWireGuardLifecycle(t, func(t *testing.T, native, clash []byte, port, echo int) {
		checkNativeWireGuard(t, native, echo)
		checkMihomoWireGuard(t, clash, port, echo)
	})
}

func wireGuardClientCommand(t *testing.T, input, name string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), name, args...)
	cmd.Stdin = strings.NewReader(input)
	if err := cmd.Run(); err != nil {
		t.Fatalf("%s %s: %v", filepath.Base(name), args[0], err)
	}
}

func checkNativeWireGuard(t *testing.T, profile []byte, echo int) {
	t.Helper()
	// Feed only wg(8) fields via stdin. Apply the peer address ourselves and
	// restrict the fixture route to the in-memory echo service.
	var fields []string
	var address string
	for line := range strings.SplitSeq(string(profile), "\n") {
		switch {
		case strings.HasPrefix(line, "Address = "):
			address = strings.TrimPrefix(line, "Address = ")
		case strings.HasPrefix(line, "DNS = "), strings.HasPrefix(line, "MTU = "):
			continue
		default:
			fields = append(fields, line)
		}
	}
	if address != "10.66.66.3/32" {
		t.Fatal("unexpected native peer address")
	}
	wireGuardClientCommand(t, "", "ip", "link", "add", "sxtest", "type", "wireguard")
	wireGuardClientCommand(t, strings.Join(fields, "\n"), os.Getenv("SUPERXRAY_TEST_WG_BINARY"), "setconf", "sxtest", "/dev/stdin")
	wireGuardClientCommand(t, "", "ip", "address", "add", address, "dev", "sxtest")
	wireGuardClientCommand(t, "", "ip", "link", "set", "dev", "sxtest", "up")
	wireGuardClientCommand(t, "", "ip", "route", "add", "10.66.66.1/32", "dev", "sxtest")
	for _, network := range []string{"tcp", "udp"} {
		checkWireGuardEcho(t, network, fmt.Sprintf("10.66.66.1:%d", echo))
	}
	wireGuardClientCommand(t, "", "ip", "link", "del", "sxtest")
	t.Log("native WireGuard subscription TCP/UDP passed")
}

func checkMihomoWireGuard(t *testing.T, body []byte, port, echo int) {
	t.Helper()
	var profile ClashConfig
	if err := yaml.Unmarshal(body, &profile); err != nil || len(profile.Proxies) != 1 {
		t.Fatal("invalid Mihomo subscription")
	}
	name, ok := profile.Proxies[0]["name"].(string)
	if !ok || name == "" {
		t.Fatal("Mihomo subscription missing proxy name")
	}
	local := fmt.Sprintf("127.0.0.1:%d", port)
	config, err := yaml.Marshal(map[string]any{
		"log-level": "error", "mode": "rule", "proxies": profile.Proxies,
		"tunnels": []map[string]any{{
			"network": []string{"tcp", "udp"}, "address": local,
			"target": fmt.Sprintf("10.66.66.1:%d", echo), "proxy": name,
		}},
		"rules": []string{"MATCH," + name},
	})
	if err != nil {
		t.Fatal("encode Mihomo config")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, config, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Getenv("SUPERXRAY_TEST_MIHOMO_BINARY"), "-d", dir, "-f", path)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cancel()
		_ = cmd.Wait()
	}()
	// Mihomo binds the local tunnel before it can forward data. A completed
	// round trip is the readiness signal. The measured requests below use
	// fresh connections and fail on the first forwarding error.
	started := time.Now()
	for {
		conn, err := net.DialTimeout("tcp", local, time.Second)
		if err == nil {
			err = wireGuardEcho(conn, []byte("ready"), time.Now().Add(time.Second))
			conn.Close()
		}
		if err == nil {
			break
		}
		if time.Since(started) >= 10*time.Second {
			t.Fatalf("Mihomo tunnel did not become ready: %v", err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Logf("Mihomo tunnel ready after %v", time.Since(started).Round(time.Millisecond))
	checkWireGuardEcho(t, "tcp", local)
	checkWireGuardEcho(t, "udp", local)
	t.Log("Mihomo subscription TCP/UDP passed")
}
