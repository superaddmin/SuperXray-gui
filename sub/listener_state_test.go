package sub

import (
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/superaddmin/SuperXray-gui/v2/database"
	"github.com/superaddmin/SuperXray-gui/v2/web/global"
)

func TestListenerStateFollowsActualSubscriptionServer(t *testing.T) {
	setupSubscriptionDiagnosticDB(t)
	settings := database.NewRepositories(database.GetDB()).Settings
	if err := settings.Save("subEnable", "false"); err != nil {
		t.Fatal(err)
	}
	disabled := NewServer()
	if err := disabled.Start(); err != nil {
		t.Fatal(err)
	}
	defer disabled.Stop()
	if got := disabled.ListenerState(); got != global.SubscriptionDisabled {
		t.Fatalf("disabled subscription listener state = %v", got)
	}

	for key, value := range map[string]string{"subEnable": "true", "subListen": "127.0.0.1", "subPort": "0"} {
		if err := settings.Save(key, value); err != nil {
			t.Fatal(err)
		}
	}
	server := NewServer()
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	defer server.Stop()
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get("http://" + server.listener.Addr().String() + "/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got := server.ListenerState(); got != global.SubscriptionListening {
		t.Fatalf("bound subscription listener state = %v", got)
	}
	if err := server.listener.Close(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for server.ListenerState() == global.SubscriptionListening && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if got := server.ListenerState(); got != global.SubscriptionUnavailable {
		t.Fatalf("unexpected Serve exit left listener state %v", got)
	}
}

func TestInvalidSubscriptionTLSDoesNotStartPlaintextListener(t *testing.T) {
	setupSubscriptionDiagnosticDB(t)
	settings := database.NewRepositories(database.GetDB()).Settings
	for key, value := range map[string]string{"subEnable": "true", "subListen": "127.0.0.1", "subPort": "0"} {
		if err := settings.Save(key, value); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	broken := filepath.Join(dir, "bad.pem")
	if err := os.WriteFile(broken, []byte("invalid fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, cert, key string }{
		{"certificate only", broken, ""},
		{"key only", "", broken},
		{"invalid PEM", broken, broken},
		{"missing PEM", filepath.Join(dir, "missing.crt"), filepath.Join(dir, "missing.key")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := settings.Save("subCertFile", tc.cert); err != nil {
				t.Fatal(err)
			}
			if err := settings.Save("subKeyFile", tc.key); err != nil {
				t.Fatal(err)
			}
			server := NewServer()
			defer server.Stop()
			err := server.Start()
			if err == nil || server.ListenerState() != global.SubscriptionUnavailable || server.listener != nil {
				t.Fatal("invalid TLS configuration did not leave the subscription listener unavailable")
			}
			if strings.Contains(err.Error(), dir) {
				t.Fatal("subscription startup error contained a certificate path")
			}
		})
	}
}

func TestValidSubscriptionTLSAcceptsHTTPS(t *testing.T) {
	setupSubscriptionDiagnosticDB(t)
	fixture := httptest.NewTLSServer(nil)
	defer fixture.Close()
	pair := fixture.TLS.Certificates[0]
	privateKey, err := x509.MarshalPKCS8PrivateKey(pair.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	certFile, keyFile := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	if err := os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: pair.Certificate[0]}), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privateKey}), 0600); err != nil {
		t.Fatal(err)
	}
	settings := database.NewRepositories(database.GetDB()).Settings
	for key, value := range map[string]string{
		"subEnable": "true", "subListen": "127.0.0.1", "subPort": "0",
		"subCertFile": certFile, "subKeyFile": keyFile,
	} {
		if err := settings.Save(key, value); err != nil {
			t.Fatal(err)
		}
	}
	server := NewServer()
	defer server.Stop()
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	client := fixture.Client()
	client.Timeout = 2 * time.Second
	resp, err := client.Get("https://" + server.listener.Addr().String() + "/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.TLS == nil || len(resp.TLS.VerifiedChains) == 0 || server.ListenerState() != global.SubscriptionListening {
		t.Fatal("configured TLS listener did not serve a verified HTTPS response")
	}
}
