package state

import (
	"context"
	"fmt"
	"os"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	dbtypes "github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

// LockStatus says whether a backend's state is locked and by whom.
type LockStatus struct {
	Locked bool `json:"locked"`
	// ID is the lock ID to pass to force-unlock.
	ID      string `json:"id,omitempty"`
	Who     string `json:"who,omitempty"`
	Created string `json:"created,omitempty"`
	// Where names the lock: a file, object or DynamoDB item.
	Where string `json:"where,omitempty"`
	// Stale is set when the holder is known to have exited, so the next
	// command clears the lock (local backend only).
	Stale bool `json:"stale,omitempty"`
}

// LockInspector is a Backend that can say who holds its lock.
type LockInspector interface {
	LockStatus(ctx context.Context) (*LockStatus, error)
}

// InspectLock returns b's LockInspector, looking through wrappers.
func InspectLock(b Backend) (LockInspector, bool) {
	for b != nil {
		if i, ok := b.(LockInspector); ok {
			return i, true
		}
		u, ok := b.(Unwrapper)
		if !ok {
			return nil, false
		}
		b = u.Unwrap()
	}
	return nil, false
}

var (
	_ LockInspector = (*Manager)(nil)
	_ LockInspector = (*s3Backend)(nil)
	_ LockInspector = (*gcsBackend)(nil)
)

// LockStatus reads the lock file.
func (m *Manager) LockStatus(context.Context) (*LockStatus, error) {
	if _, err := os.Stat(m.lockPath()); os.IsNotExist(err) {
		return &LockStatus{Where: m.lockPath()}, nil
	} else if err != nil {
		return nil, err
	}
	f := m.readLockFile()
	locked := m.lockedError().(*LockedError)
	return &LockStatus{Locked: true, ID: locked.ID, Who: locked.Who, Created: locked.Created, Where: m.lockPath(), Stale: m.lockIsStale(f)}, nil
}

// LockStatus reads the lock object, then the DynamoDB item, whichever are
// configured.
func (b *s3Backend) LockStatus(ctx context.Context) (*LockStatus, error) {
	if b.useLockfile {
		where := fmt.Sprintf("s3://%s/%s", b.bucket, b.lockObjectKey())
		info, _, err := b.readLockFile(ctx)
		if err != nil {
			return nil, fmt.Errorf("failed to read %s: %w", where, err)
		}
		if info != nil {
			return &LockStatus{Locked: true, ID: info.ID, Who: info.Who, Created: info.Created, Where: where}, nil
		}
		if b.dynamoDBTable == "" {
			return &LockStatus{Where: where}, nil
		}
	}
	if b.dynamoDBTable == "" {
		return nil, fmt.Errorf("the s3 backend has neither useLockfile nor dynamodbTable, so state is never locked")
	}
	where := fmt.Sprintf("DynamoDB table %s, item %s", b.dynamoDBTable, b.key)
	out, err := b.dbClient.GetItem(ctx, &dynamodb.GetItemInput{
		TableName: aws.String(b.dynamoDBTable), Key: b.lockKey(), ConsistentRead: aws.Bool(true),
	})
	if err != nil {
		return nil, fmt.Errorf("failed to read the lock from %s: %w", where, err)
	}
	if out.Item == nil {
		return &LockStatus{Where: where}, nil
	}
	str := func(k string) string {
		if v, ok := out.Item[k].(*dbtypes.AttributeValueMemberS); ok {
			return v.Value
		}
		return ""
	}
	return &LockStatus{Locked: true, ID: str("Info"), Who: str("Who"), Created: str("Created"), Where: where}, nil
}

// LockStatus reads the lock object.
func (b *gcsBackend) LockStatus(ctx context.Context) (*LockStatus, error) {
	where := fmt.Sprintf("gs://%s/%s.lock", b.bucket, b.object)
	info, _, err := b.readLock(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to read %s: %w", where, err)
	}
	if info == nil {
		return &LockStatus{Where: where}, nil
	}
	return &LockStatus{Locked: true, ID: info.ID, Who: info.Who, Created: info.Created, Where: where}, nil
}
