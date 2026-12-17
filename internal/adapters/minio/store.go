package minio

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"strings"
	"time"

	minio "github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/streamio"
)

type Store struct {
	client *minio.Client
	bucket string
}

type Options struct {
	Secure    bool
	Region    string
	PathStyle bool
}

func New(endpoint, accessKey, secretKey, bucket string, secure bool) (*Store, error) {
	return NewWithOptions(endpoint, accessKey, secretKey, bucket, Options{Secure: secure})
}

func NewWithOptions(endpoint, accessKey, secretKey, bucket string, opts Options) (*Store, error) {
	if strings.TrimSpace(endpoint) == "" || strings.TrimSpace(accessKey) == "" || strings.TrimSpace(secretKey) == "" || strings.TrimSpace(bucket) == "" {
		return nil, domain.ErrValidation
	}
	minioOpts := &minio.Options{
		Creds:  credentials.NewStaticV4(accessKey, secretKey, ""),
		Secure: opts.Secure,
		Region: strings.TrimSpace(opts.Region),
	}
	if opts.PathStyle {
		minioOpts.BucketLookup = minio.BucketLookupPath
	}
	client, err := minio.New(strings.TrimSpace(endpoint), minioOpts)
	if err != nil {
		return nil, err
	}
	return &Store{client: client, bucket: bucket}, nil
}

func (s *Store) Put(ctx context.Context, key, contentType string, content []byte) (application.StoredObject, error) {
	sum := sha256.Sum256(content)
	digest := hex.EncodeToString(sum[:])
	return s.PutStream(ctx, key, contentType, bytes.NewReader(content), int64(len(content)), digest)
}

func (s *Store) PutStream(ctx context.Context, key, contentType string, r io.Reader, size int64, digest string) (application.StoredObject, error) {
	if s == nil || s.client == nil || strings.TrimSpace(key) == "" || r == nil || size <= 0 || len(digest) != sha256.Size*2 {
		return application.StoredObject{}, domain.ErrValidation
	}
	if strings.TrimSpace(contentType) == "" {
		contentType = "application/octet-stream"
	}
	_, err := s.client.PutObject(ctx, s.bucket, key, r, size, minio.PutObjectOptions{DisableMultipart: true, ContentType: contentType, UserMetadata: map[string]string{"sha256": digest}})
	if err != nil {
		return application.StoredObject{}, err
	}
	stored, err := s.StatAttachment(ctx, key)
	if err != nil {
		return application.StoredObject{}, err
	}
	if stored.Size != size || !strings.EqualFold(stored.SHA256, digest) {
		return application.StoredObject{}, domain.ErrConflict
	}
	stored.ContentType = contentType
	return stored, nil
}

func (s *Store) StatAttachment(ctx context.Context, key string) (application.StoredObject, error) {
	if s == nil || s.client == nil || strings.TrimSpace(key) == "" {
		return application.StoredObject{}, domain.ErrValidation
	}
	info, err := s.client.StatObject(ctx, s.bucket, key, minio.StatObjectOptions{})
	if err != nil {
		return application.StoredObject{}, err
	}
	return application.StoredObject{
		Key: key, ContentType: info.ContentType, Size: info.Size, SHA256: info.Metadata.Get("X-Amz-Meta-Sha256"),
	}, nil
}

func (s *Store) PresignGet(ctx context.Context, key string, expiry time.Duration) (string, error) {
	if s == nil || s.client == nil || strings.TrimSpace(key) == "" || expiry <= 0 || expiry > 15*time.Minute {
		return "", domain.ErrValidation
	}
	if _, err := s.client.StatObject(ctx, s.bucket, key, minio.StatObjectOptions{}); err != nil {
		response := minio.ToErrorResponse(err)
		if response.Code == "NoSuchKey" || response.Code == "NoSuchBucket" || response.StatusCode == 404 {
			return "", domain.ErrNotFound
		}
		return "", err
	}
	value, err := s.client.PresignedGetObject(ctx, s.bucket, key, expiry, nil)
	if err != nil {
		return "", err
	}
	return value.String(), nil
}

func (s *Store) ReadContent(ctx context.Context, key string, maxBytes int64) ([]byte, error) {
	var b bytes.Buffer
	if err := s.ReadInto(ctx, key, maxBytes, &b); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func (s *Store) ReadInto(ctx context.Context, key string, maxBytes int64, w io.Writer) error {
	if s == nil || s.client == nil || strings.TrimSpace(key) == "" || maxBytes <= 0 || w == nil {
		return domain.ErrValidation
	}
	info, err := s.client.StatObject(ctx, s.bucket, key, minio.StatObjectOptions{})
	if err != nil {
		response := minio.ToErrorResponse(err)
		if response.StatusCode == 404 || response.Code == "NoSuchKey" || response.Code == "NoSuchBucket" {
			return domain.ErrNotFound
		}
		return err
	}
	if info.Size > maxBytes {
		return domain.ErrConflict
	}
	var opts minio.GetObjectOptions
	if err := opts.SetMatchETag(info.ETag); err != nil {
		return err
	}
	object, err := s.client.GetObject(ctx, s.bucket, key, opts)
	if err != nil {
		return err
	}
	defer object.Close()
	n, err := streamio.CopyAtMost(w, object, maxBytes)
	if err != nil {
		return err
	}
	if n != info.Size {
		return domain.ErrConflict
	}
	return nil
}

func (s *Store) Delete(ctx context.Context, key string) error {
	if s == nil || s.client == nil || strings.TrimSpace(key) == "" {
		return domain.ErrValidation
	}
	if err := s.client.RemoveObject(ctx, s.bucket, key, minio.RemoveObjectOptions{}); err != nil {
		return err
	}
	return nil
}

var _ application.ObjectStore = (*Store)(nil)
var _ application.AttachmentObjectReader = (*Store)(nil)
var _ application.AttachmentObjectDeleter = (*Store)(nil)
