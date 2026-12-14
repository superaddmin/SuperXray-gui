package entity

import "testing"

func TestAllSettingCheckValidAcceptsEmptyPanelProxy(t *testing.T) {
	settings := validAllSettingForTest()
	settings.PanelProxy = ""

	if err := settings.CheckValid(); err != nil {
		t.Fatalf("CheckValid rejected empty PanelProxy: %v", err)
	}
}

func TestSubscriptionPrefixesAndMux(t *testing.T) {
	for _, prefix := range []string{"", "  ", "sub", "/sub//", "/foo/../sub", "/:id", "/*catchAll", "/bad?query", "/bad#fragment", "/bad\npath"} {
		s := validAllSettingForTest()
		s.SubEnable, s.SubJsonEnable, s.SubJsonPath = true, true, prefix
		if s.CheckValid() == nil {
			t.Errorf("invalid or conflicting path accepted: %q", prefix)
		}
	}
	s := validAllSettingForTest()
	s.SubEnable, s.SubJsonPath, s.SubPath = true, "/a/b", " a//b "
	if err := s.CheckValid(); err != nil || s.SubPath != "/a/b/" {
		t.Fatalf("normalize with disabled JSON endpoint: %s, %v", s.SubPath, err)
	}
	for _, mux := range []string{"null", "[]", "true", "{invalid"} {
		s.SubJsonMux = mux
		if s.CheckValid() == nil {
			t.Errorf("invalid mux accepted: %q", mux)
		}
	}
}

func TestDisabledSubscriptionPathsArePreservedUntilEnabled(t *testing.T) {
	s := validAllSettingForTest()
	s.SubEnable = true
	s.SubJsonPath, s.SubClashPath = "/old/:json", "/*old"
	if err := s.CheckValid(); err != nil || s.SubJsonPath != "/old/:json" || s.SubClashPath != "/*old" {
		t.Fatalf("disabled subscription paths should be left untouched: %v", err)
	}
	s.SubJsonEnable = true
	if s.CheckValid() == nil {
		t.Error("enabled JSON route must be validated")
	}
	s.SubJsonEnable, s.SubClashEnable = false, true
	if s.CheckValid() == nil {
		t.Error("enabled Clash route must be validated")
	}
}

func TestAllSettingCheckValidRejectsInvalidPanelProxy(t *testing.T) {
	for _, proxyURL := range []string{"ftp://127.0.0.1:21", "http://", "socks5://"} {
		t.Run(proxyURL, func(t *testing.T) {
			settings := validAllSettingForTest()
			settings.PanelProxy = proxyURL

			if err := settings.CheckValid(); err == nil {
				t.Fatalf("CheckValid accepted invalid PanelProxy %q", proxyURL)
			}
		})
	}
}

func TestAllSettingCheckValidAcceptsSupportedPanelProxy(t *testing.T) {
	for _, proxyURL := range []string{
		"http://127.0.0.1:18080",
		"https://proxy.example.test:18443",
		"socks5://user:password@127.0.0.1:1080",
		"socks5h://127.0.0.1:1080",
	} {
		t.Run(proxyURL, func(t *testing.T) {
			settings := validAllSettingForTest()
			settings.PanelProxy = proxyURL

			if err := settings.CheckValid(); err != nil {
				t.Fatalf("CheckValid rejected supported PanelProxy %q: %v", proxyURL, err)
			}
		})
	}
}

func validAllSettingForTest() *AllSetting {
	return &AllSetting{
		WebPort:      2053,
		SubPort:      2096,
		WebBasePath:  "/super/",
		SubPath:      "/sub/",
		SubJsonPath:  "/json/",
		SubClashPath: "/clash/",
		TimeLocation: "Local",
	}
}

func TestAllSettingRejectsOverlappingListenerAddresses(t *testing.T) {
	cases := []struct {
		web, sub string
		overlap  bool
	}{
		{"", "0.0.0.0", true},
		{"0.0.0.0", "::", true},
		{"::", "127.0.0.1", true},
		{"0:0:0:0:0:0:0:0", "::1", true},
		{"127.0.0.1", "::ffff:127.0.0.1", true},
		{"::1", "0:0:0:0:0:0:0:1", true},
		{"127.0.0.1", "127.0.0.2", false},
		{"127.0.0.1", "::1", false},
		{"2001:db8::1", "2001:db8::2", false},
	}
	for _, test := range cases {
		t.Run(test.web+"/"+test.sub, func(t *testing.T) {
			settings := validAllSettingForTest()
			settings.WebPort = settings.SubPort
			settings.WebListen, settings.SubListen = test.web, test.sub
			if err := settings.CheckValid(); (err != nil) != test.overlap {
				t.Fatalf("CheckValid() = %v, overlap = %v", err, test.overlap)
			}
			settings.WebPort++
			if err := settings.CheckValid(); err != nil {
				t.Fatalf("different ports must remain valid: %v", err)
			}
		})
	}
}
