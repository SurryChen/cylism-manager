package api_test

import (
	api "github.com/cylism/cylism-manager/internal/api"
	"github.com/cylism/cylism-manager/internal/bootstrap"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestRegisterRoutesSnapshot(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	container, err := bootstrap.NewContainer(bootstrap.Config{DBPath: "file:router-snapshot?mode=memory&cache=shared", EncryptionKey: make([]byte, 32), JWTSecret: []byte("router-snapshot-secret"), AccessTokenTTL: time.Hour, RefreshTokenTTL: 24 * time.Hour})
	if err != nil {
		t.Fatalf("create container: %v", err)
	}
	api.RegisterRoutes(r, container.BuildRouteDependencies())

	actual := routePaths(r)
	const snapshotPath = "testdata/routes.golden"
	if os.Getenv("UPDATE_ROUTE_SNAPSHOT") == "1" {
		if err := os.WriteFile(snapshotPath, []byte(strings.Join(actual, "\n")+"\n"), 0o644); err != nil {
			t.Fatalf("write route snapshot: %v", err)
		}
		return
	}
	wantSnapshot, err := os.ReadFile(snapshotPath)
	if err != nil {
		t.Fatalf("read route snapshot: %v", err)
	}
	expected := strings.FieldsFunc(string(wantSnapshot), func(r rune) bool { return r == '\n' || r == '\r' })
	if missing, unexpected := routeDiff(expected, actual); len(missing) > 0 || len(unexpected) > 0 {
		t.Fatalf("route snapshot changed:\nmissing: %s\nunexpected: %s", strings.Join(missing, ", "), strings.Join(unexpected, ", "))
	}
}

// routePaths returns a sorted, human-reviewable snapshot of the complete
// registered method/path set. UPDATE_ROUTE_SNAPSHOT=1 intentionally refreshes
// its golden file when a route change has been reviewed.
func routePaths(r *gin.Engine) []string {
	paths := make([]string, 0, len(r.Routes()))
	for _, route := range r.Routes() {
		paths = append(paths, route.Method+" "+route.Path)
	}
	sort.Strings(paths)
	return paths
}

func routeDiff(want, actual []string) (missing, unexpected []string) {
	wantSet := make(map[string]struct{}, len(want))
	for _, route := range want {
		wantSet[route] = struct{}{}
	}
	actualSet := make(map[string]struct{}, len(actual))
	for _, route := range actual {
		actualSet[route] = struct{}{}
	}
	for _, route := range want {
		if _, ok := actualSet[route]; !ok {
			missing = append(missing, route)
		}
	}
	for _, route := range actual {
		if _, ok := wantSet[route]; !ok {
			unexpected = append(unexpected, route)
		}
	}
	return missing, unexpected
}

func TestRegisterRoutesDoesNotFallbackUnknownAPI(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	container, err := bootstrap.NewContainer(bootstrap.Config{DBPath: "file:router-fallback?mode=memory&cache=shared", EncryptionKey: make([]byte, 32), JWTSecret: []byte("router-fallback-secret")})
	if err != nil {
		t.Fatalf("create container: %v", err)
	}
	api.RegisterRoutes(r, container.BuildRouteDependencies())
	req := httptest.NewRequest(http.MethodGet, "/api/route-that-does-not-exist", nil)
	resp := httptest.NewRecorder()
	r.ServeHTTP(resp, req)
	if resp.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", resp.Code)
	}
}

func TestProductRoutesRequireAuthentication(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	container, err := bootstrap.NewContainer(bootstrap.Config{DBPath: "file:router-products?mode=memory&cache=shared", EncryptionKey: make([]byte, 32), JWTSecret: []byte("router-products-secret")})
	if err != nil {
		t.Fatal(err)
	}
	api.RegisterRoutes(r, container.BuildRouteDependencies())
	for _, route := range []struct{ method, path string }{{"GET", "/api/products"}, {"GET", "/api/products/1"}, {"GET", "/api/products/resource-options"}, {"POST", "/api/products"}, {"PUT", "/api/products/1"}, {"DELETE", "/api/products/1"}, {"POST", "/api/products/clear"}, {"POST", "/api/products/website-icon"}} {
		res := httptest.NewRecorder()
		r.ServeHTTP(res, httptest.NewRequest(route.method, route.path, nil))
		if res.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s: %d", route.method, route.path, res.Code)
		}
	}
}

func TestAlertHistoryRoutesRequireAuthentication(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	container, err := bootstrap.NewContainer(bootstrap.Config{DBPath: ":memory:", EncryptionKey: make([]byte, 32), JWTSecret: []byte("router-history-secret")})
	if err != nil {
		t.Fatal(err)
	}
	api.RegisterRoutes(r, container.BuildRouteDependencies())
	for _, path := range []string{"/api/monitoring/alerts/history", "/api/clusters/2/monitoring/alerts/history?view=frequency", "/api/clusters/2/monitoring/alerts/suppression-rules", "/api/monitoring/alerts/suppression-rules"} {
		res := httptest.NewRecorder()
		r.ServeHTTP(res, httptest.NewRequest(http.MethodGet, path, nil))
		if res.Code != http.StatusUnauthorized {
			t.Fatalf("%s: %d", path, res.Code)
		}
	}
}

func TestNodeRemovalRoutesRequireAuthentication(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	container, err := bootstrap.NewContainer(bootstrap.Config{DBPath: "file:router-removal?mode=memory&cache=shared", EncryptionKey: make([]byte, 32), JWTSecret: []byte("router-removal-secret")})
	if err != nil {
		t.Fatal(err)
	}
	api.RegisterRoutes(router, container.BuildRouteDependencies())
	for _, route := range []struct{ method, path string }{{"GET", "/api/clusters/1/nodes/2/removal-plan"}, {"POST", "/api/clusters/1/nodes/2/remove"}, {"GET", "/api/servers/2/k3s-cleanup"}, {"POST", "/api/servers/2/k3s-cleanup"}} {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(route.method, route.path, nil))
		if response.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s: %d", route.method, route.path, response.Code)
		}
	}
}

func TestCloudPermissionRouteRequiresAuthentication(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	container, err := bootstrap.NewContainer(bootstrap.Config{DBPath: "file:router-cloud-permissions?mode=memory&cache=shared", EncryptionKey: make([]byte, 32), JWTSecret: []byte("router-cloud-permissions-secret")})
	if err != nil {
		t.Fatalf("create container: %v", err)
	}
	api.RegisterRoutes(r, container.BuildRouteDependencies())
	req := httptest.NewRequest(http.MethodGet, "/api/cloud/connections/1/permissions", nil)
	resp := httptest.NewRecorder()
	r.ServeHTTP(resp, req)
	if resp.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401: %s", resp.Code, resp.Body.String())
	}
}

func TestAccessCertificateRoutesRequireAuthentication(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	container, err := bootstrap.NewContainer(bootstrap.Config{DBPath: "file:router-access-certificates?mode=memory&cache=shared", EncryptionKey: make([]byte, 32), JWTSecret: []byte("router-access-certificates-secret")})
	if err != nil {
		t.Fatalf("create container: %v", err)
	}
	api.RegisterRoutes(r, container.BuildRouteDependencies())
	for _, path := range []string{"/api/access-certificates", "/api/access-certificates/ca"} {
		request := httptest.NewRequest(http.MethodPost, path, nil)
		response := httptest.NewRecorder()
		r.ServeHTTP(response, request)
		if response.Code != http.StatusUnauthorized {
			t.Fatalf("%s = %d, want 401", path, response.Code)
		}
	}
}
