package state

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	dbtypes "github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	"github.com/picklr-io/picklr/internal/eval"
	"github.com/picklr-io/picklr/internal/ir"
)

// s3Backend implements Backend for AWS S3 + optional DynamoDB locking.
type s3Backend struct {
	bucket        string
	key           string
	region        string
	dynamoDBTable string
	useLockfile   bool
	encrypt       bool
	kmsKeyID      string
	profile       string
	roleARN       string
	externalID    string
	sessionName   string
	endpoint      string

	evaluator *eval.Evaluator
	s3Client  *s3.Client
	dbClient  *dynamodb.Client
	lockID    string

	lockFileInfo *httpLockInfo
	lockFileETag string

	// read is the ETag of the state object this process last read or
	// wrote; writes are conditional on it.
	read readVersion
}

func newS3Backend(config map[string]string, evaluator *eval.Evaluator) (Backend, error) {
	bucket := config["bucket"]
	if bucket == "" {
		return nil, fmt.Errorf("s3 backend requires 'bucket' configuration")
	}

	key := config["key"]
	if key == "" {
		key = "picklr/state.pkl"
	}

	region := config["region"]
	if region == "" {
		region = "us-east-1"
	}

	b := &s3Backend{
		bucket:        bucket,
		key:           key,
		region:        region,
		dynamoDBTable: config["dynamodb_table"],
		useLockfile:   config["use_lockfile"] == "true",
		encrypt:       config["encrypt"] == "true",
		kmsKeyID:      config["kms_key_id"],
		profile:       config["profile"],
		roleARN:       config["role_arn"],
		externalID:    config["external_id"],
		sessionName:   config["session_name"],
		endpoint:      config["endpoint"],
		evaluator:     evaluator,
	}

	if err := b.initClients(); err != nil {
		return nil, fmt.Errorf("failed to initialize S3 backend: %w", err)
	}

	return b, nil
}

func (b *s3Backend) initClients() error {
	ctx := context.Background()

	var opts []func(*awsconfig.LoadOptions) error
	opts = append(opts, awsconfig.WithRegion(b.region))
	if b.profile != "" {
		opts = append(opts, awsconfig.WithSharedConfigProfile(b.profile))
	}

	cfg, err := awsconfig.LoadDefaultConfig(ctx, opts...)
	if err != nil {
		return fmt.Errorf("unable to load AWS config: %w", err)
	}
	if b.roleARN != "" {
		if err := b.assumeRole(ctx, &cfg); err != nil {
			return err
		}
	}

	b.s3Client = s3.NewFromConfig(cfg, func(o *s3.Options) {
		// S3-compatible stores often return no checksum; don't warn on every read.
		o.DisableLogOutputChecksumValidationSkipped = true
		if b.endpoint != "" {
			o.BaseEndpoint = aws.String(b.endpoint)
			o.UsePathStyle = true
		}
	})

	if b.dynamoDBTable != "" {
		b.dbClient = dynamodb.NewFromConfig(cfg, func(o *dynamodb.Options) {
			if b.endpoint != "" {
				o.BaseEndpoint = aws.String(b.endpoint)
			}
		})
	}

	return nil
}

func (b *s3Backend) Read(ctx context.Context) (*ir.State, error) {
	content, err := b.ReadRaw(ctx)
	if err != nil {
		return nil, err
	}
	if content == nil {
		return &ir.State{Version: 1, Serial: 0}, nil
	}
	return loadStateBytes(ctx, b.evaluator, content)
}

// ReadRaw returns the stored state as it is, encrypted or not; nil when
// there is none.
func (b *s3Backend) ReadRaw(ctx context.Context) ([]byte, error) {
	result, err := b.s3Client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(b.bucket),
		Key:    aws.String(b.key),
	})
	if err != nil {
		var nsk *s3types.NoSuchKey
		if errors.As(err, &nsk) {
			b.read.set("", true)
			return nil, nil
		}
		// Also handle 404 via the error message for S3 API variations
		if strings.Contains(err.Error(), "NoSuchKey") || strings.Contains(err.Error(), "404") {
			b.read.set("", true)
			return nil, nil
		}
		return nil, fmt.Errorf("failed to read state from s3://%s/%s: %w", b.bucket, b.key, err)
	}
	defer result.Body.Close()

	var buf bytes.Buffer
	if _, err := buf.ReadFrom(result.Body); err != nil {
		return nil, fmt.Errorf("failed to read S3 object body: %w", err)
	}
	b.read.set(aws.ToString(result.ETag), false)
	return buf.Bytes(), nil
}

func (b *s3Backend) Write(ctx context.Context, state *ir.State) error {
	encrypted, err := encodeState(state)
	if err != nil {
		return err
	}

	input := &s3.PutObjectInput{
		Bucket: aws.String(b.bucket),
		Key:    aws.String(b.key),
		Body:   bytes.NewReader(encrypted),
	}
	b.setEncryption(input)
	// Replace only the state this process read (or create it only if there
	// was none), so a concurrent writer's state isn't silently overwritten.
	if known, missing, etag := b.read.get(); known {
		if missing {
			input.IfNoneMatch = aws.String("*")
		} else if etag != "" {
			input.IfMatch = aws.String(etag)
		}
	}

	out, err := b.s3Client.PutObject(ctx, input)
	if err != nil {
		if isPreconditionFailed(err) {
			return stateChangedError(fmt.Sprintf("s3://%s/%s", b.bucket, b.key))
		}
		return fmt.Errorf("failed to write state to s3://%s/%s: %w", b.bucket, b.key, err)
	}
	b.read.set(aws.ToString(out.ETag), false)
	return nil
}

// Lock takes the lock file (useLockfile) and the DynamoDB lock
// (dynamodbTable), whichever are configured; with neither, state isn't
// locked.
func (b *s3Backend) Lock() error {
	if b.useLockfile {
		if err := b.lockFile(context.Background()); err != nil {
			return err
		}
	}
	if b.dynamoDBTable == "" {
		return nil
	}
	if err := b.lockDynamoDB(); err != nil {
		if b.useLockfile {
			_ = b.unlockFile(context.Background())
		}
		return err
	}
	return nil
}

func (b *s3Backend) lockDynamoDB() error {

	b.lockID = NewLineage()
	_, err := b.dbClient.PutItem(context.Background(), &dynamodb.PutItemInput{
		TableName: aws.String(b.dynamoDBTable),
		Item: map[string]dbtypes.AttributeValue{
			"LockID":  &dbtypes.AttributeValueMemberS{Value: b.key},
			"Info":    &dbtypes.AttributeValueMemberS{Value: b.lockID},
			"Who":     &dbtypes.AttributeValueMemberS{Value: lockOwner()},
			"Created": &dbtypes.AttributeValueMemberS{Value: time.Now().UTC().Format(time.RFC3339)},
		},
		ConditionExpression: aws.String("attribute_not_exists(LockID)"),
	})
	if err != nil {
		b.lockID = ""
		var ccf *dbtypes.ConditionalCheckFailedException
		if errors.As(err, &ccf) {
			return b.lockedError()
		}
		return fmt.Errorf("failed to acquire lock: %w", err)
	}

	return nil
}

func (b *s3Backend) lockKey() map[string]dbtypes.AttributeValue {
	return map[string]dbtypes.AttributeValue{"LockID": &dbtypes.AttributeValueMemberS{Value: b.key}}
}

func (b *s3Backend) lockedError() error {
	out, err := b.dbClient.GetItem(context.Background(), &dynamodb.GetItemInput{
		TableName: aws.String(b.dynamoDBTable), Key: b.lockKey(), ConsistentRead: aws.Bool(true),
	})
	if err != nil || out.Item == nil {
		return &LockedError{}
	}
	str := func(k string) string {
		if v, ok := out.Item[k].(*dbtypes.AttributeValueMemberS); ok {
			return v.Value
		}
		return ""
	}
	return &LockedError{ID: str("Info"), Who: str("Who"), Created: str("Created")}
}

// ForceUnlock deletes the lock file and the lock item that hold the given
// lock ID.
func (b *s3Backend) ForceUnlock(id string) error {
	if !b.useLockfile && b.dynamoDBTable == "" {
		return fmt.Errorf("the s3 backend has neither useLockfile nor dynamodbTable, so state is never locked")
	}
	if b.useLockfile {
		err := b.forceUnlockFile(context.Background(), id)
		if b.dynamoDBTable == "" || err == nil {
			if err == nil && b.dynamoDBTable != "" {
				_ = b.forceUnlockDynamoDB(id)
			}
			return err
		}
	}
	return b.forceUnlockDynamoDB(id)
}

func (b *s3Backend) forceUnlockDynamoDB(id string) error {
	_, err := b.dbClient.DeleteItem(context.Background(), &dynamodb.DeleteItemInput{
		TableName:                 aws.String(b.dynamoDBTable),
		Key:                       b.lockKey(),
		ConditionExpression:       aws.String("Info = :id"),
		ExpressionAttributeValues: map[string]dbtypes.AttributeValue{":id": &dbtypes.AttributeValueMemberS{Value: id}},
	})
	if err != nil {
		var ccf *dbtypes.ConditionalCheckFailedException
		if errors.As(err, &ccf) {
			return fmt.Errorf("state is not locked with ID %q", id)
		}
		return fmt.Errorf("failed to release lock: %w", err)
	}
	return nil
}

func (b *s3Backend) Unlock() error {
	fileErr := b.unlockFile(context.Background())
	if err := b.unlockDynamoDB(); err != nil {
		return err
	}
	return fileErr
}

func (b *s3Backend) unlockDynamoDB() error {
	if b.dynamoDBTable == "" || b.lockID == "" {
		return nil
	}
	defer func() { b.lockID = "" }()

	_, err := b.dbClient.DeleteItem(context.Background(), &dynamodb.DeleteItemInput{
		TableName: aws.String(b.dynamoDBTable),
		Key:       b.lockKey(),
		// Only release our own lock.
		ConditionExpression: aws.String("Info = :id"),
		ExpressionAttributeValues: map[string]dbtypes.AttributeValue{
			":id": &dbtypes.AttributeValueMemberS{Value: b.lockID},
		},
	})
	if err != nil {
		var ccf *dbtypes.ConditionalCheckFailedException
		if errors.As(err, &ccf) {
			return nil
		}
		return fmt.Errorf("failed to release lock: %w", err)
	}

	return nil
}

// UnlockedReason says the state isn't locked when neither a lock file nor a
// DynamoDB table is configured.
func (b *s3Backend) UnlockedReason() string {
	if b.useLockfile || b.dynamoDBTable != "" {
		return ""
	}
	return "the s3 backend has no locking configured, so two commands can change state at the same time: set useLockfile = true (or dynamodbTable) in Backend.S3"
}

// setEncryption asks S3 to encrypt an object at rest: with the KMS key when
// kmsKeyId is set (SSE-KMS), else with S3's own keys when encrypt is set.
func (b *s3Backend) setEncryption(input *s3.PutObjectInput) {
	switch {
	case b.kmsKeyID != "":
		input.ServerSideEncryption = s3types.ServerSideEncryptionAwsKms
		input.SSEKMSKeyId = aws.String(b.kmsKeyID)
	case b.encrypt:
		input.ServerSideEncryption = s3types.ServerSideEncryptionAes256
	}
}

// assumeRole replaces cfg's credentials with the role's, assuming it with
// the credentials cfg already has. It assumes the role once up front so a
// role that can't be assumed fails with an error naming it, not on the
// first S3 call.
func (b *s3Backend) assumeRole(ctx context.Context, cfg *aws.Config) error {
	client := sts.NewFromConfig(*cfg, func(o *sts.Options) {
		if b.endpoint != "" {
			o.BaseEndpoint = aws.String(b.endpoint)
		}
	})
	provider := stscreds.NewAssumeRoleProvider(client, b.roleARN, func(o *stscreds.AssumeRoleOptions) {
		o.RoleSessionName = "picklr"
		if b.sessionName != "" {
			o.RoleSessionName = b.sessionName
		}
		if b.externalID != "" {
			o.ExternalID = aws.String(b.externalID)
		}
	})
	cfg.Credentials = aws.NewCredentialsCache(provider)
	if _, err := cfg.Credentials.Retrieve(ctx); err != nil {
		return fmt.Errorf("assume role %s for the s3 backend: %w", b.roleARN, err)
	}
	return nil
}
