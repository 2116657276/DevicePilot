package httpadapter

import (
	"bytes"
	"mime/multipart"
	"net/http/httptest"
	"os"
	"testing"
)

func TestUploadCleanupAfterFilePart(t *testing.T) {
	for _, tc := range []struct {
		name, manifest string
		want           bool
	}{
		{"at limit", "abcd", true}, {"over limit", "abcde", false}, {"truncated", "abc", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("TMPDIR", dir)
			var body bytes.Buffer
			w := multipart.NewWriter(&body)
			part, err := w.CreateFormFile("file", "data.txt")
			if err != nil {
				t.Fatal(err)
			}
			if _, err = part.Write([]byte("test")); err != nil {
				t.Fatal(err)
			}
			if err = w.WriteField("manifest", tc.manifest); err != nil {
				t.Fatal(err)
			}
			if tc.name != "truncated" {
				if err = w.Close(); err != nil {
					t.Fatal(err)
				}
			}
			req := httptest.NewRequest("POST", "/", &body)
			req.Header.Set("Content-Type", w.FormDataContentType())
			rec := httptest.NewRecorder()
			form, ok := readUpload(rec, req, 4, 4, "oversize")
			if ok {
				form.Close()
			}
			if ok != tc.want || (!ok && rec.Code < 400) {
				t.Fatalf("ok=%t status=%d", ok, rec.Code)
			}
			if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
				t.Fatalf("files=%v err=%v", files, err)
			}
		})
	}
}

func TestUploadTempStorageUnavailable(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir()+"/missing")
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	if _, err := w.CreateFormFile("file", "data.txt"); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/", &body)
	req.Header.Set("Content-Type", w.FormDataContentType())
	rec := httptest.NewRecorder()
	form, ok := readUpload(rec, req, 4, 0, "oversize")
	if ok {
		form.Close()
	}
	if ok || rec.Code != 503 {
		t.Fatalf("ok=%t status=%d", ok, rec.Code)
	}
}
