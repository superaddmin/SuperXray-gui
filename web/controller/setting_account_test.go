package controller

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/gin-gonic/gin"
	"github.com/superaddmin/SuperXray-gui/v2/database"
	"github.com/superaddmin/SuperXray-gui/v2/database/model"
	"github.com/superaddmin/SuperXray-gui/v2/util/crypto"
	"github.com/superaddmin/SuperXray-gui/v2/web/session"
)

func TestUpdateCredentialsReturnsRotatedSessionToken(t *testing.T) {
	if err := database.InitDB(filepath.Join(t.TempDir(), "panel.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.CloseDB() })
	hash, err := crypto.HashPasswordAsBcrypt("fixture")
	if err != nil {
		t.Fatal(err)
	}
	user := model.User{Username: "owner", Password: hash}
	if err := database.GetDB().Create(&user).Error; err != nil {
		t.Fatal(err)
	}

	router := gin.New()
	router.Use(sessions.Sessions("panel", cookie.NewStore([]byte("test-only-cookie-signing-key"))))
	NewXUIController(router.Group("/"))
	router.GET("/session", func(c *gin.Context) {
		session.SetLoginUser(c, &user)
		c.String(http.StatusOK, session.EnsureCSRFToken(c))
	})
	initial := httptest.NewRecorder()
	router.ServeHTTP(initial, httptest.NewRequest(http.MethodGet, "/session", nil))
	oldToken := initial.Body.String()
	post := func(path string, values url.Values, cookies []*http.Cookie, token string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(values.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("X-CSRF-Token", token)
		for _, stored := range cookies {
			req.AddCookie(stored)
		}
		response := httptest.NewRecorder()
		router.ServeHTTP(response, req)
		return response
	}
	update := post("/panel/setting/updateUser", url.Values{
		"oldUsername": {"owner"}, "oldPassword": {"fixture"},
		"newUsername": {"renamed"}, "newPassword": {"updated-fixture"},
	}, initial.Result().Cookies(), oldToken)
	token := update.Header().Get("X-CSRF-Token")
	if update.Code != http.StatusOK || token == "" || token == oldToken {
		t.Fatal("credential update did not return a rotated CSRF token")
	}
	cookies := update.Result().Cookies()
	if current := post("/panel/setting/defaultSettings", nil, cookies, token); current.Code != http.StatusOK {
		t.Fatalf("using the new token returned HTTP %d", current.Code)
	}
	if stale := post("/panel/setting/defaultSettings", nil, cookies, oldToken); stale.Code != http.StatusForbidden {
		t.Fatalf("using the old token returned HTTP %d", stale.Code)
	}
}
