package minio

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
)

func TestNewRequiresExplicitCredentialsAndBucket(t *testing.T) {
	if _, err := New("127.0.0.1:9000", "", "secret", "devicecopilot", false); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("missing access key error = %v", err)
	}
}

func TestPresignGetRejectsLongLivedURLsBeforeNetworkAccess(t *testing.T) {
	store, err := New("127.0.0.1:9000", "access", "secret", "devicecopilot", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.PresignGet(context.Background(), "knowledge/key", 16*time.Minute); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("long-lived URL error = %v", err)
	}
}
