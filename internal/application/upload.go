package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"

	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/streamio"
)

// StagedUpload owns a private, bounded file. Only StageUpload sets its digest.
type StagedUpload struct {
	file   *os.File
	size   int64
	digest string
}

func StageUpload(src io.Reader, limit int64) (*StagedUpload, error) {
	f, err := os.CreateTemp("", "devicepilot-upload-*")
	if err != nil {
		return nil, err
	}
	u := &StagedUpload{file: f}
	h := sha256.New()
	u.size, err = streamio.CopyAtMost(io.MultiWriter(f, h), src, limit+1)
	if err != nil || u.size > limit {
		u.Close()
		if err != nil {
			return nil, err
		}
		return nil, &UploadLimitError{}
	}
	u.digest = hex.EncodeToString(h.Sum(nil))
	return u, nil
}

type UploadLimitError struct{}

func (*UploadLimitError) Error() string { return "upload exceeds limit" }

func (u *StagedUpload) Close() {
	u.file.Close()
	os.Remove(u.file.Name())
}

func (u *StagedUpload) metadata(content []byte) (int64, string) {
	if u != nil {
		return u.size, u.digest
	}
	sum := sha256.Sum256(content)
	return int64(len(content)), hex.EncodeToString(sum[:])
}

type streamStore interface {
	PutStream(context.Context, string, string, io.Reader, int64, string) (StoredObject, error)
}

func (u *StagedUpload) put(ctx context.Context, store ObjectStore, key, media string, content []byte) (StoredObject, error) {
	if u == nil {
		return store.Put(ctx, key, media, content)
	}
	r := io.NewSectionReader(u.file, 0, u.size)
	if dst, ok := store.(streamStore); ok {
		return dst.PutStream(ctx, key, media, r, u.size, u.digest)
	}
	// In-memory adapters retain the byte API.
	content, err := io.ReadAll(r)
	if err != nil || int64(len(content)) != u.size {
		return StoredObject{}, domain.ErrDependency
	}
	return store.Put(ctx, key, media, content)
}
