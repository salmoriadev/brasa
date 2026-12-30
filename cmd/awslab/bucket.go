package main

import (
	"context"
	"errors"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"

	"github.com/salmoriadev/brasa/internal/cloudlab"
)

func (l lab) accountID() *string {
	if l.Live {
		return &l.Account
	}
	return nil
}

func (l lab) createBucket(ctx context.Context) error {
	name := l.Name()
	tags := []types.Tag{{Key: new(cloudlab.Tag), Value: &l.Run}}
	in := &s3.CreateBucketInput{Bucket: &name, CreateBucketConfiguration: &types.CreateBucketConfiguration{Tags: tags}}
	if _, err := l.bucket.CreateBucket(ctx, in); err != nil {
		return err
	}
	// Moto 5.2.7 silently ignores tags on CreateBucket. If interrupted
	// between calls, refuse to adopt the untagged bucket even locally.
	if !l.Live {
		if _, err := l.bucket.PutBucketTagging(ctx, &s3.PutBucketTaggingInput{Bucket: &name, Tagging: &types.Tagging{TagSet: tags}}); err != nil {
			return err
		}
	}
	if err := l.ownedBucket(ctx); err != nil {
		return err
	}
	if _, err := l.bucket.PutPublicAccessBlock(ctx, &s3.PutPublicAccessBlockInput{
		Bucket: &name, ExpectedBucketOwner: l.accountID(), PublicAccessBlockConfiguration: &types.PublicAccessBlockConfiguration{
			BlockPublicAcls: new(true), IgnorePublicAcls: new(true), BlockPublicPolicy: new(true), RestrictPublicBuckets: new(true),
		},
	}); err != nil {
		return err
	}
	_, err := l.bucket.PutBucketLifecycleConfiguration(ctx, &s3.PutBucketLifecycleConfigurationInput{
		Bucket: &name, ExpectedBucketOwner: l.accountID(),
		LifecycleConfiguration: &types.BucketLifecycleConfiguration{Rules: []types.LifecycleRule{{
			ID: new("expire-profiles"), Filter: &types.LifecycleRuleFilter{Prefix: new("")}, Status: types.ExpirationStatusEnabled,
			Expiration: &types.LifecycleExpiration{Days: new(int32(1))},
		}}},
	})
	return err
}

func (l lab) ownedBucket(ctx context.Context) error {
	tags, err := l.bucket.GetBucketTagging(ctx, &s3.GetBucketTaggingInput{Bucket: new(l.Name()), ExpectedBucketOwner: l.accountID()})
	if err != nil {
		return err
	}
	for _, t := range tags.TagSet {
		if aws.ToString(t.Key) == cloudlab.Tag && aws.ToString(t.Value) == l.Run {
			return nil
		}
	}
	return errOwner
}

func (l lab) inspectBucket(ctx context.Context, remove bool) (bool, error) {
	err := l.ownedBucket(ctx)
	if apiError(err) == "NoSuchBucket" {
		return false, nil
	}
	if err != nil || !remove {
		return true, err
	}
	// Always fetch the first remaining page. Pagination tokens need not
	// survive deletion, and a successful DeleteObjects can include errors.
	name := l.Name()
	for {
		page, err := l.bucket.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: &name, ExpectedBucketOwner: l.accountID()})
		if err != nil {
			return true, err
		}
		if err := l.ownedBucket(ctx); err != nil {
			return true, err
		}
		if len(page.Contents) == 0 {
			_, err = l.bucket.DeleteBucket(ctx, &s3.DeleteBucketInput{Bucket: &name, ExpectedBucketOwner: l.accountID()})
			return true, err
		}
		keys := make([]types.ObjectIdentifier, len(page.Contents))
		for i, o := range page.Contents {
			keys[i].Key = o.Key
		}
		result, err := l.bucket.DeleteObjects(ctx, &s3.DeleteObjectsInput{
			Bucket: &name, ExpectedBucketOwner: l.accountID(), Delete: &types.Delete{Objects: keys, Quiet: new(true)},
		})
		if err != nil {
			return true, err
		}
		if len(result.Errors) > 0 {
			return true, errors.New("incomplete batch deletion")
		}
	}
}
