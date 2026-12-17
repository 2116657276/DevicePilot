package minio

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/2116657276/DevicePilot/internal/domain"
)

func TestNewRequiresExplicitCredentialsAndBucket(t *testing.T) {
	if _, err := New("127.0.0.1:9000", "", "secret", "devicepilot", false); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("missing access key error = %v", err)
	}
}

func TestPresignGetRejectsLongLivedURLsBeforeNetworkAccess(t *testing.T) {
	store, err := New("127.0.0.1:9000", "access", "secret", "devicepilot", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.PresignGet(context.Background(), "knowledge/key", 16*time.Minute); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("long-lived URL error = %v", err)
	}
}

func TestNewWithOptionsUsesPathStyleAndExplicitRegionWithoutLocationLookup(t *testing.T) {
	payload := []byte("r2-compatibility-payload")
	sum := sha256.Sum256(payload)
	digest := hex.EncodeToString(sum[:])

	var sawPut, sawHead bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.RawQuery, "location") {
			t.Errorf("unexpected GetBucketLocation request when explicit region is configured: %s?%s", r.URL.Path, r.URL.RawQuery)
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if r.URL.Path != "/dp-r2-bucket/attachments/sample.txt" {
			t.Errorf("expected path-style request path, got %q", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		auth := r.Header.Get("Authorization")
		if !strings.Contains(auth, "/auto/s3/aws4_request") {
			t.Errorf("expected SigV4 credential scope with auto region, got %q", auth)
		}
		switch r.Method {
		case http.MethodPut:
			sawPut = true
			_, _ = io.Copy(io.Discard, r.Body)
			w.Header().Set("ETag", `"etag-r2-sample"`)
			w.WriteHeader(http.StatusOK)
		case http.MethodHead:
			sawHead = true
			w.Header().Set("Content-Type", "text/plain")
			w.Header().Set("Content-Length", "24")
			w.Header().Set("Last-Modified", time.Now().UTC().Format(http.TimeFormat))
			w.Header().Set("ETag", `"etag-r2-sample"`)
			w.Header().Set("X-Amz-Meta-Sha256", digest)
			w.WriteHeader(http.StatusOK)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	}))
	defer server.Close()

	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	store, err := NewWithOptions(parsed.Host, "r2-access", "r2-secret", "dp-r2-bucket", Options{
		Secure:    false,
		Region:    "auto",
		PathStyle: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	stored, err := store.Put(context.Background(), "attachments/sample.txt", "text/plain", payload)
	if err != nil {
		t.Fatalf("Put failed: %v", err)
	}
	if !sawPut || !sawHead || stored.Size != int64(len(payload)) || stored.SHA256 != digest {
		t.Fatalf("unexpected put result: sawPut=%v sawHead=%v stored=%+v", sawPut, sawHead, stored)
	}
	presigned, err := store.PresignGet(context.Background(), "attachments/sample.txt", 5*time.Minute)
	if err != nil {
		t.Fatalf("PresignGet failed: %v", err)
	}
	if !strings.Contains(presigned, "/dp-r2-bucket/attachments/sample.txt") || !strings.Contains(presigned, "%2Fauto%2Fs3%2Faws4_request") {
		t.Fatalf("unexpected presigned URL: %s", presigned)
	}
}
