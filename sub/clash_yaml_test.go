package sub

import (
	"strings"
	"testing"
)

func TestMarshalClashYAMLQuotesAmbiguousStrings(t *testing.T) {
	data, err := marshalClashYAML(map[string]any{
		"proxies": []map[string]any{{"name": "2351e1", "password": "1234"}},
	})
	if err != nil {
		t.Fatalf("marshal clash yaml: %v", err)
	}
	text := string(data)
	if !strings.Contains(text, "'2351e1'") || !strings.Contains(text, "'1234'") {
		t.Fatalf("ambiguous strings were not quoted: %s", text)
	}
}

func TestMarshalClashYAMLLeavesOrdinaryStringsUnchanged(t *testing.T) {
	data, err := marshalClashYAML(map[string]any{"name": "example.test"})
	if err != nil {
		t.Fatalf("marshal clash yaml: %v", err)
	}
	if strings.Contains(string(data), "'example.test'") {
		t.Fatalf("ordinary string was unnecessarily quoted: %s", data)
	}
}

func TestMarshalClashConfigQuotesNestedStrings(t *testing.T) {
	data, err := marshalClashYAML(ClashConfig{
		Proxies:     []map[string]any{{"name": "2351e1", "reality-opts": map[string]any{"short-id": "321e4"}}},
		ProxyGroups: []map[string]any{{"proxies": []string{"2351e1"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	out := string(data)
	if strings.Count(out, "'2351e1'") != 2 || !strings.Contains(out, "'321e4'") || strings.Contains(out, "dns:") {
		t.Fatalf("unexpected Clash YAML scalar or optional field: %s", data)
	}
}
