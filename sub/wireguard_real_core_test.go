package sub

import (
	"bytes"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/superaddmin/SuperXray-gui/v2/database/model"
)

func TestRealXrayWireGuardSubscriptions(t *testing.T) {
	binary := os.Getenv("SUPERXRAY_TEST_XRAY_BINARY")
	if binary == "" {
		t.Skip("set SUPERXRAY_TEST_XRAY_BINARY to run isolated real-core integration")
	}
	const host = "127.0.0.1"
	type object = map[string]any
	echoPort := wireGuardEchoServer(t)
	ports := wireGuardTestPorts(t, 4)
	serverPort := ports[0]
	secret, public := wireGuardTestKeys(t)
	settings := object{"secretKey": secret, "pubKey": public, "noKernelTun": true, "address": []string{"10.66.66.1/24"}}
	raw, err := json.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	in := model.Inbound{Protocol: model.WireGuard, Listen: host, Port: serverPort, Settings: string(raw)}
	inbounds := []object{{"listen": host, "port": serverPort, "protocol": "wireguard", "settings": settings, "tag": "server"}}
	// Only traffic arriving from the server may reach the echo service.
	echoSettings := object{"redirect": fmt.Sprintf("%s:%d", host, echoPort), "finalRules": []object{
		{"action": "allow", "ip": []string{host}, "port": echoPort},
		{"action": "block"},
	}}
	outbounds := []any{object{"protocol": "blackhole"}, object{"protocol": "freedom", "tag": "echo", "settings": echoSettings}}
	rules := []object{{"inboundTag": []string{"server"}, "outboundTag": "echo"}}
	var serverPeers []object
	var clients []string
	for i := range 3 {
		tag := fmt.Sprintf("peer-%d", i)
		private, pub := wireGuardTestKeys(t)
		var pskBytes [32]byte
		rand.Read(pskBytes[:])
		psk := base64.StdEncoding.EncodeToString(pskBytes[:])
		address := []string{fmt.Sprintf("10.66.66.%d/32", i+2)}
		serverPeers = append(serverPeers, object{"publicKey": pub, "preSharedKey": psk, "allowedIPs": address})
		peer := wireguardPeer{PrivateKey: private, PublicKey: pub, PreSharedKey: psk, AllowedIPs: address, Enable: true}
		var outbound Outbound
		if err := json.Unmarshal((&SubJsonService{}).genWireguard(&in, peer, host), &outbound); err != nil || outbound.Protocol != "wireguard" {
			t.Fatal("invalid WireGuard subscription JSON")
		}
		outbound.Tag = tag
		outbounds = append(outbounds, outbound)
		port := ports[i+1]
		clients = append(clients, fmt.Sprintf("%s:%d", host, port))
		inbounds = append(inbounds, object{"listen": host, "port": port, "protocol": "tunnel", "tag": tag,
			"settings": object{"address": "10.66.66.1", "port": echoPort, "network": "tcp,udp"}})
		rules = append(rules, object{"inboundTag": []string{tag}, "outboundTag": tag})
	}
	settings["peers"] = serverPeers
	config, err := json.Marshal(object{"inbounds": inbounds, "outbounds": outbounds, "routing": object{"rules": rules}})
	if err != nil {
		t.Fatal(err)
	}
	// Keep generated secrets off disk and out of process arguments and logs.
	cmd := exec.CommandContext(t.Context(), binary, "run", "-format", "json", "-config", "stdin:")
	cmd.Stdin = bytes.NewReader(config)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Wait() })
	for i, client := range clients {
		t.Run(fmt.Sprintf("peer-%d", i), func(t *testing.T) {
			t.Parallel()
			// A successful TCP round trip also confirms readiness for UDP.
			checkWireGuardEcho(t, "tcp", client)
			checkWireGuardEcho(t, "udp", client)
		})
	}
}

func checkWireGuardEcho(t *testing.T, network, client string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	conn, err := net.DialTimeout(network, client, time.Second)
	for err != nil && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
		conn, err = net.DialTimeout(network, client, time.Second)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := wireGuardEcho(conn, []byte(t.Name()+network), deadline); err != nil {
		t.Fatalf("%s echo mismatch: %v", network, err)
	}
}

func wireGuardEcho(conn net.Conn, want []byte, deadline time.Time) error {
	if err := conn.SetDeadline(deadline); err != nil {
		return err
	}
	if _, err := conn.Write(want); err != nil {
		return err
	}
	got := make([]byte, len(want))
	if _, err := io.ReadFull(conn, got); err != nil {
		return err
	}
	if !bytes.Equal(want, got) {
		return fmt.Errorf("unexpected echo payload")
	}
	return nil
}

func wireGuardTestKeys(t *testing.T) (string, string) {
	t.Helper()
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(key.Bytes()), base64.StdEncoding.EncodeToString(key.PublicKey().Bytes())
}

func wireGuardTestPorts(t *testing.T, count int) []int {
	t.Helper()
	ports := make([]int, count)
	// Keep earlier pairs bound until the entire set is distinct.
	for i := range ports {
		tcp, udp := wireGuardTestSockets(t)
		defer tcp.Close()
		defer udp.Close()
		ports[i] = tcp.Addr().(*net.TCPAddr).Port
	}
	return ports
}

func wireGuardTestSockets(t *testing.T) (net.Listener, net.PacketConn) {
	t.Helper()
	// Windows may exclude different ephemeral port ranges for UDP and TCP.
	var lastErr error
	for range 32 {
		udp, err := net.ListenPacket("udp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		tcp, err := net.Listen("tcp4", udp.LocalAddr().String())
		if err == nil {
			return tcp, udp
		}
		lastErr = err
		udp.Close()
	}
	t.Fatalf("no shared UDP/TCP loopback port after 32 attempts: %v", lastErr)
	return nil, nil
}

func wireGuardEchoServer(t *testing.T) int {
	t.Helper()
	tcp, udp := wireGuardTestSockets(t)
	t.Cleanup(func() { tcp.Close(); udp.Close() })
	go func() {
		for {
			conn, err := tcp.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				conn.SetDeadline(time.Now().Add(10 * time.Second))
				_, _ = io.Copy(conn, conn)
			}()
		}
	}()
	go func() {
		buf := make([]byte, 512)
		for {
			n, addr, err := udp.ReadFrom(buf)
			if err != nil {
				return
			}
			_, _ = udp.WriteTo(buf[:n], addr)
		}
	}()
	return tcp.Addr().(*net.TCPAddr).Port
}
