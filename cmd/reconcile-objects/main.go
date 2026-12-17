package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	minio "github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"github.com/2116657276/DevicePilot/internal/platform/config"
)

var managedPrefixes = []string{
	"diagnostic-attachments/",
	"knowledge/",
}

type listedObject struct {
	Key          string
	LastModified time.Time
}

type reconcileSummary struct {
	Mode       string   `json:"mode"`
	MinAge     string   `json:"minAge"`
	Scanned    int      `json:"scanned"`
	Referenced int      `json:"referenced"`
	Orphan     int      `json:"orphan"`
	Deleted    int      `json:"deleted"`
	OrphanKeys []string `json:"orphanKeys"`
}

func main() {
	minAge := flag.Duration("min-age", 10*time.Minute, "minimum object age before it is eligible for orphan cleanup")
	dryRun := flag.Bool("dry-run", true, "report orphans without deleting (default)")
	apply := flag.Bool("apply", false, "delete orphan objects from MinIO")
	flag.Parse()

	if *minAge < 0 {
		fatalf("min-age must be non-negative: %s", *minAge)
	}
	_ = *dryRun

	cfg, err := config.Load()
	if err != nil {
		fatalf("load config: %v", err)
	}
	if strings.TrimSpace(cfg.DatabaseURL) == "" {
		fatalf("DATABASE_URL is required")
	}
	if strings.TrimSpace(cfg.MinIOEndpoint) == "" || strings.TrimSpace(cfg.MinIOAccessKey) == "" || strings.TrimSpace(cfg.MinIOSecretKey) == "" || strings.TrimSpace(cfg.MinIOBucket) == "" {
		fatalf("MINIO_ENDPOINT, MINIO_ACCESS_KEY, MINIO_SECRET_KEY, and MINIO_BUCKET are required")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		fatalf("connect postgres: %v", err)
	}
	defer pool.Close()

	minioOpts := &minio.Options{
		Creds:  credentials.NewStaticV4(cfg.MinIOAccessKey, cfg.MinIOSecretKey, ""),
		Secure: cfg.MinIOUseSSL,
		Region: cfg.MinIORegion,
	}
	if cfg.MinIOForcePathStyle {
		minioOpts.BucketLookup = minio.BucketLookupPath
	}
	minioClient, err := minio.New(strings.TrimSpace(cfg.MinIOEndpoint), minioOpts)
	if err != nil {
		fatalf("create minio client: %v", err)
	}

	now := time.Now().UTC()
	objects, err := listManagedObjects(ctx, minioClient, cfg.MinIOBucket, managedPrefixes)
	if err != nil {
		fatalf("list minio objects: %v", err)
	}

	referenced, err := loadReferencedObjectKeys(ctx, pool)
	if err != nil {
		fatalf("query referenced object keys: %v", err)
	}

	scanned, orphanKeys := findOrphanObjects(objects, referenced, now, *minAge)

	mode := "dry-run"
	deleted := 0
	if *apply {
		mode = "apply"
		for _, key := range orphanKeys {
			if err := minioClient.RemoveObject(ctx, cfg.MinIOBucket, key, minio.RemoveObjectOptions{}); err != nil {
				fatalf("delete orphan object %q: %v", key, err)
			}
			deleted++
		}
	}

	summary := reconcileSummary{
		Mode:       mode,
		MinAge:     minAge.String(),
		Scanned:    scanned,
		Referenced: len(referenced),
		Orphan:     len(orphanKeys),
		Deleted:    deleted,
		OrphanKeys: orphanKeys,
	}
	encoder := json.NewEncoder(os.Stdout)
	if err := encoder.Encode(summary); err != nil {
		fatalf("encode summary: %v", err)
	}
}

func listManagedObjects(ctx context.Context, client *minio.Client, bucket string, prefixes []string) ([]listedObject, error) {
	var objects []listedObject
	for _, prefix := range prefixes {
		for info := range client.ListObjects(ctx, bucket, minio.ListObjectsOptions{Prefix: prefix, Recursive: true}) {
			if info.Err != nil {
				return nil, fmt.Errorf("prefix %q: %w", prefix, info.Err)
			}
			if strings.TrimSpace(info.Key) == "" {
				continue
			}
			objects = append(objects, listedObject{
				Key:          info.Key,
				LastModified: info.LastModified.UTC(),
			})
		}
	}
	return objects, nil
}

func loadReferencedObjectKeys(ctx context.Context, pool *pgxpool.Pool) (map[string]struct{}, error) {
	rows, err := pool.Query(ctx, `
		SELECT object_key FROM diagnostic_attachments WHERE object_key <> ''
		UNION
		SELECT object_key FROM document_revisions WHERE object_key <> ''
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	referenced := make(map[string]struct{})
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		if key != "" {
			referenced[key] = struct{}{}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return referenced, nil
}

func findOrphanObjects(objects []listedObject, referenced map[string]struct{}, now time.Time, minAge time.Duration) (int, []string) {
	cutoff := now.Add(-minAge)
	orphanKeys := make([]string, 0)
	for _, obj := range objects {
		if obj.Key == "" {
			continue
		}
		if obj.LastModified.After(cutoff) {
			continue
		}
		if _, ok := referenced[obj.Key]; ok {
			continue
		}
		orphanKeys = append(orphanKeys, obj.Key)
	}
	sort.Strings(orphanKeys)
	return len(objects), orphanKeys
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}
