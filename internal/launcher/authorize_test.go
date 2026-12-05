package launcher

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/EntropicEquanimity/antro/internal/session"
)

func TestSecretOnlyGoesToAntro(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "session.key"), []byte("0123456789abcdef0123456789abcdef\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := dataDir
	SetDataDir(dir)
	defer SetDataDir(old)

	antro := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"app":"antro","status":"ok"}`))
	}))
	defer antro.Close()
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<html>hello</html>`))
	}))
	defer other.Close()

	req, _ := http.NewRequest("POST", antro.URL+"/api/v1/x", nil)
	Authorize(req)
	if req.Header.Get(session.Header) == "" {
		t.Fatal("antro should get the secret")
	}
	req, _ = http.NewRequest("POST", other.URL+"/api/v1/x", nil)
	Authorize(req)
	if req.Header.Get(session.Header) != "" {
		t.Fatal("a stranger on the port must not get the secret")
	}
}
