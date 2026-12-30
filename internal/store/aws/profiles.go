package aws

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"regexp"

	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"

	"github.com/salmoriadev/brasa/internal/store"
)

type profiles struct {
	client *s3.Client
	bucket string
	owner  *string
}

// OpenProfiles connects to a path-style S3 emulator.
func OpenProfiles(ctx context.Context, endpoint, bucket string) (store.Profiles, error) {
	cfg, err := config(endpoint)
	if err != nil {
		return nil, err
	}
	client := s3.NewFromConfig(cfg, func(o *s3.Options) { o.UsePathStyle = true })
	_, err = client.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: &bucket})
	if err != nil && !errors.As(err, new(*types.BucketAlreadyOwnedByYou)) {
		return nil, err
	}
	return &profiles{client: client, bucket: bucket}, nil
}

func identify(data []byte) store.ProfileID {
	return store.ProfileID(fmt.Sprintf("%x", sha256.Sum256(data)))
}

const maxProfile = 2 << 20 // collector's compressed profile limit

func (p *profiles) Put(ctx context.Context, data []byte) (store.ProfileID, error) {
	if len(data) > maxProfile {
		return "", errors.New("profile too large")
	}
	id := identify(data)
	_, err := p.client.PutObject(ctx, &s3.PutObjectInput{ExpectedBucketOwner: p.owner, Bucket: &p.bucket, Key: new(string(id)), Body: bytes.NewReader(data)})
	if err != nil {
		return "", err
	}
	return id, nil
}

var validID = regexp.MustCompile("^[a-f0-9]{64}$")

func (p *profiles) Get(ctx context.Context, id store.ProfileID) ([]byte, error) {
	if !validID.MatchString(string(id)) {
		return nil, store.ErrNotFound
	}
	out, err := p.client.GetObject(ctx, &s3.GetObjectInput{ExpectedBucketOwner: p.owner, Bucket: &p.bucket, Key: new(string(id))})
	if errors.As(err, new(*types.NoSuchKey)) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = out.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(out.Body, maxProfile+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxProfile || identify(data) != id {
		return nil, errors.New("profile integrity check failed")
	}
	return data, nil
}
