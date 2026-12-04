package cloud

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	authapi "github.com/cylism/cylism-manager/internal/api/auth"
	"github.com/cylism/cylism-manager/internal/model"
	"github.com/cylism/cylism-manager/internal/service/auth"
	cloudservice "github.com/cylism/cylism-manager/internal/service/cloud"
	"github.com/cylism/cylism-manager/internal/store"
	"github.com/gin-gonic/gin"
)

func TestOSSCredentialsResolvePlatformAdministrator(t *testing.T) {
	db, err := store.New(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	soleUser := &model.User{Username: "existing-owner"}
	if err := db.CreateUser(soleUser); err != nil {
		t.Fatal(err)
	}
	secret := []byte("test-secret")
	h := NewHandler(nil, db).WithOSSCredentials(cloudservice.NewOSSCredentialService(nil, db), db, "configured-admin")
	r := gin.New()
	r.GET("/:id/:container", authapi.JWTAuthMiddleware(secret), h.ListOSSCredentials)

	check := func(label string, id uint, username string, want int) {
		t.Helper()
		jwt, err := auth.GenerateAccessToken(secret, id, username, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodGet, "/1/private-assets", nil)
		req.Header.Set("Authorization", "Bearer "+jwt)
		res := httptest.NewRecorder()
		r.ServeHTTP(res, req)
		if res.Code != want || res.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: got status %d, want %d, body %s", label, res.Code, want, res.Body.String())
		}
	}
	check("existing account with different bootstrap name", soleUser.ID, soleUser.Username, http.StatusOK)
	check("legacy session missing username", soleUser.ID, "", http.StatusUnauthorized)
	check("unknown account", soleUser.ID+100, "configured-admin", http.StatusForbidden)

	configuredUser := &model.User{Username: "configured-admin"}
	if err := db.CreateUser(configuredUser); err != nil {
		t.Fatal(err)
	}
	check("another account in multi-user deployment", soleUser.ID, soleUser.Username, http.StatusForbidden)
	check("configured administrator", configuredUser.ID, configuredUser.Username, http.StatusOK)
}
