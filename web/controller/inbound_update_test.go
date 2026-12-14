package controller

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestBindInboundUpdateRequiresExplicitToggleValue(t *testing.T) {
	for _, tc := range []struct {
		json, form               string
		invalid, toggle, enabled bool
	}{
		{`{"enableOnly":true}`, "enableOnly=true", true, true, false},
		{`{"enableOnly":true,"enable":false}`, "enableOnly=true&enable=false", false, true, false},
		{`{"enableOnly":true,"enable":true}`, "enableOnly=true&enable=true", false, true, true},
		{`{"remark":"edit","enable":true}`, "remark=edit&enable=true", false, false, true},
		{`{"remark":"edit"}`, "remark=edit", false, false, false},
	} {
		for mime, body := range map[string]string{"application/json": tc.json, "application/x-www-form-urlencoded": tc.form} {
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Request = httptest.NewRequest("POST", "/", strings.NewReader(body))
			ctx.Request.Header.Set("Content-Type", mime)
			got, err := bindInboundUpdate(ctx)
			if (err != nil) != tc.invalid || got.EnableOnly != tc.toggle || got.Inbound.Enable != tc.enabled ||
				(!tc.toggle && got.Remark != "edit") {
				t.Fatalf("%s: enableOnly=%t enable=%t remark=%q err=%v", body, got.EnableOnly, got.Inbound.Enable, got.Remark, err)
			}
		}
	}
}
