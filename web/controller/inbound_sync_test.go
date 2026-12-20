package controller

import (
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestInboundSyncHeaderDescribesOnlyCurrentWrite(t *testing.T) {
	controller := &InboundController{}
	before := controller.xrayService.IsNeedRestartAndSetFalse()
	t.Cleanup(func() {
		controller.xrayService.IsNeedRestartAndSetFalse()
		if before {
			controller.xrayService.SetToNeedRestart()
		}
	})
	for _, tc := range []struct {
		pending bool
		header  string
	}{{true, "pending"}, {false, "synced"}} {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		controller.reportInboundSync(c, tc.pending)
		c.JSON(200, gin.H{"success": true})
		if got := rec.Result().Header.Get("X-Xray-Sync"); got != tc.header {
			t.Fatalf("sync header = %q, want %q", got, tc.header)
		}
	}
	if !controller.xrayService.IsNeedRestartAndSetFalse() {
		t.Fatal("a later success must not clear the first write's restart request")
	}
}
