package state

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	smithy "github.com/aws/smithy-go"
)

// The S3 lock file is an object next to the state, `<key>.lock`, created
// with If-None-Match: * so only one writer can hold it (S3 conditional
// writes). It holds the lock info as JSON, like the GCS backend's.

func (b *s3Backend) lockObjectKey() string { return b.key + ".lock" }

// isPreconditionFailed reports whether err is S3's 412 for a failed
// conditional request.
func isPreconditionFailed(err error) bool {
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) && apiErr.ErrorCode() == "PreconditionFailed" {
		return true
	}
	var re interface{ HTTPStatusCode() int }
	return errors.As(err, &re) && re.HTTPStatusCode() == 412
}

func (b *s3Backend) lockFile(ctx context.Context) error {
	info := &httpLockInfo{
		ID:        NewLineage(),
		Operation: "picklr",
		Who:       lockOwner(),
		Created:   time.Now().UTC().Format(time.RFC3339),
		Path:      fmt.Sprintf("s3://%s/%s", b.bucket, b.key),
	}
	body, _ := json.Marshal(info)
	input := &s3.PutObjectInput{
		Bucket:      aws.String(b.bucket),
		Key:         aws.String(b.lockObjectKey()),
		Body:        bytes.NewReader(body),
		IfNoneMatch: aws.String("*"),
		ContentType: aws.String("application/json"),
	}
	b.setEncryption(input)
	out, err := b.s3Client.PutObject(ctx, input)
	if err != nil {
		if isPreconditionFailed(err) {
			existing, _, _ := b.readLockFile(ctx)
			if existing == nil {
				existing = &httpLockInfo{}
			}
			return &LockedError{ID: existing.ID, Who: existing.Who, Created: existing.Created}
		}
		return fmt.Errorf("failed to lock state at s3://%s/%s: %w", b.bucket, b.lockObjectKey(), err)
	}
	b.lockFileInfo, b.lockFileETag = info, aws.ToString(out.ETag)
	return nil
}

// readLockFile returns the lock object's info and ETag, or nil when state
// isn't locked.
func (b *s3Backend) readLockFile(ctx context.Context) (*httpLockInfo, string, error) {
	out, err := b.s3Client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(b.bucket),
		Key:    aws.String(b.lockObjectKey()),
	})
	if err != nil {
		if isNotFound(err) {
			return nil, "", nil
		}
		return nil, "", err
	}
	defer out.Body.Close()
	data, err := io.ReadAll(out.Body)
	if err != nil {
		return nil, "", err
	}
	var info httpLockInfo
	if err := json.Unmarshal(data, &info); err != nil {
		return nil, "", fmt.Errorf("unexpected lock object contents: %w", err)
	}
	return &info, aws.ToString(out.ETag), nil
}

// deleteLockFile deletes the lock object if its ETag is still etag, so a
// lock someone else has taken since is left alone.
func (b *s3Backend) deleteLockFile(ctx context.Context, etag string) error {
	_, err := b.s3Client.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket:  aws.String(b.bucket),
		Key:     aws.String(b.lockObjectKey()),
		IfMatch: aws.String(etag),
	})
	return err
}

func (b *s3Backend) unlockFile(ctx context.Context) error {
	if b.lockFileInfo == nil {
		return nil
	}
	defer func() { b.lockFileInfo, b.lockFileETag = nil, "" }()
	if err := b.deleteLockFile(ctx, b.lockFileETag); err != nil && !isPreconditionFailed(err) && !isNotFound(err) {
		return fmt.Errorf("failed to unlock state at s3://%s/%s: %w", b.bucket, b.lockObjectKey(), err)
	}
	return nil
}

func (b *s3Backend) forceUnlockFile(ctx context.Context, id string) error {
	info, etag, err := b.readLockFile(ctx)
	if err != nil {
		return fmt.Errorf("failed to read the lock on s3://%s/%s: %w", b.bucket, b.key, err)
	}
	if info == nil {
		return fmt.Errorf("state is not locked")
	}
	if info.ID != id {
		return fmt.Errorf("the state lock has ID %q, not %q", info.ID, id)
	}
	if err := b.deleteLockFile(ctx, etag); err != nil {
		return fmt.Errorf("failed to unlock state at s3://%s/%s: %w", b.bucket, b.lockObjectKey(), err)
	}
	return nil
}

// isNotFound reports whether err is S3's missing-object error.
func isNotFound(err error) bool {
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.ErrorCode() {
		case "NoSuchKey", "NotFound":
			return true
		}
	}
	var re interface{ HTTPStatusCode() int }
	return errors.As(err, &re) && re.HTTPStatusCode() == 404
}
