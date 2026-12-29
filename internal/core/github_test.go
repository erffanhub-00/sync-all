package core

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/erffanhub-00/sync-all/internal/gitx"
)

func mockAPI(t *testing.T, handler http.HandlerFunc) *GitHub {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return &GitHub{Base: srv.URL, HTTP: srv.Client(), Token: []byte("test-token")}
}

func TestOwnedReposPagination(t *testing.T) {
	api := mockAPI(t, func(w http.ResponseWriter, r *http.Request) {
		page := r.URL.Query().Get("page")
		n := 100
		if page == "2" {
			n = 3
		}
		var b strings.Builder
		b.WriteString("[")
		for i := 0; i < n; i++ {
			if i > 0 {
				b.WriteString(",")
			}
			fmt.Fprintf(&b, `{"name":"repo-%s-%d","private":true,"size":10,"default_branch":"main","owner":{"login":"user"}}`, page, i)
		}
		b.WriteString("]")
		w.Write([]byte(b.String()))
	})
	repos, err := api.OwnedRepos(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(repos) != 103 {
		t.Fatalf("got %d repos, want 103", len(repos))
	}
}

func TestRateLimitAndMalformedAndUnauthorized(t *testing.T) {
	rate := mockAPI(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", "1893456000")
		w.WriteHeader(http.StatusForbidden)
	})
	if _, err := rate.OwnedRepos(context.Background()); err == nil ||
		!strings.Contains(err.Error(), "rate limit") {
		t.Errorf("rate limit: %v", err)
	}
	bad := mockAPI(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("{not json"))
	})
	if _, err := bad.OwnedRepos(context.Background()); err == nil ||
		!strings.Contains(err.Error(), "could not read") {
		t.Errorf("malformed: %v", err)
	}
	unauth := mockAPI(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	})
	if _, err := unauth.Account(context.Background()); err == nil ||
		!strings.Contains(err.Error(), "rejected") {
		t.Errorf("unauthorized: %v", err)
	}
	// Errors must never carry the token.
	for _, api := range []*GitHub{rate, bad, unauth} {
		_, err := api.OwnedRepos(context.Background())
		if err != nil && strings.Contains(err.Error(), "test-token") {
			t.Errorf("token leaked in error: %v", err)
		}
	}
}

func TestFillCredentialAndNoLeak(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake git script is POSIX")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "git")
	body := "#!/bin/sh\ncat >/dev/null\necho 'protocol=https'\necho 'host=github.com'\necho 'username=user'\necho 'password=SECRET-VALUE-123'\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	cred, err := FillCredential(context.Background(), &gitx.Runner{Bin: script})
	if err != nil {
		t.Fatal(err)
	}
	if string(cred.Username) != "user" || string(cred.Password) != "SECRET-VALUE-123" {
		t.Fatalf("parsed credential wrong")
	}
	cred.Zero()
	if strings.Contains(string(cred.Password), "SECRET") {
		t.Error("credential not zeroed")
	}
	// Failing helper: error must not contain anything secret-shaped.
	failScript := filepath.Join(dir, "git-fail")
	os.WriteFile(failScript, []byte("#!/bin/sh\necho 'password=SECRET-VALUE-123' >&2\nexit 1\n"), 0o755)
	_, err = FillCredential(context.Background(), &gitx.Runner{Bin: failScript})
	if err == nil {
		t.Fatal("expected error")
	}
	if strings.Contains(err.Error(), "SECRET-VALUE-123") {
		t.Errorf("credential leaked in error: %v", err)
	}
}
