package main

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/aws/aws-sdk-go-v2/service/sqs/types"

	"github.com/salmoriadev/brasa/internal/cloudlab"
)

func (l lab) createQueues(ctx context.Context) error {
	makeQueue := func(name string, attrs map[string]string) (*string, error) {
		out, err := l.queues.CreateQueue(ctx, &sqs.CreateQueueInput{QueueName: &name, Tags: map[string]string{cloudlab.Tag: l.Run}, Attributes: attrs})
		if err != nil {
			return nil, err
		}
		if l.Live {
			if err := wait(ctx, time.Second); err != nil {
				return nil, err
			}
		}
		if !l.validURL(name, out.QueueUrl) {
			return nil, errOwner
		}
		return out.QueueUrl, nil
	}
	dlq, err := makeQueue(l.Name()+"-dlq", map[string]string{"MessageRetentionPeriod": "7200", "VisibilityTimeout": "0"})
	if err != nil {
		return err
	}
	attrs, err := l.queues.GetQueueAttributes(ctx, &sqs.GetQueueAttributesInput{QueueUrl: dlq, AttributeNames: []types.QueueAttributeName{types.QueueAttributeNameQueueArn}})
	if err != nil {
		return err
	}
	arn := attrs.Attributes["QueueArn"]
	if arn == "" || l.Live && arn != "arn:aws:sqs:"+l.Region+":"+l.Account+":"+l.Name()+"-dlq" {
		return errOwner
	}
	policy, err := json.Marshal(map[string]any{"deadLetterTargetArn": arn, "maxReceiveCount": 5})
	if err != nil {
		return err
	}
	_, err = makeQueue(l.Name(), map[string]string{"MessageRetentionPeriod": "3600", "RedrivePolicy": string(policy)})
	return err
}

func (l lab) validURL(name string, u *string) bool {
	if l.Live {
		return aws.ToString(u) == "https://sqs."+l.Region+".amazonaws.com/"+l.Account+"/"+name
	}
	return strings.HasSuffix(aws.ToString(u), "/"+name)
}

func (l lab) inspectQueue(name string) probe {
	return func(ctx context.Context, remove bool) (bool, error) {
		q, err := l.queues.GetQueueUrl(ctx, &sqs.GetQueueUrlInput{QueueName: &name})
		if err != nil {
			switch apiError(err) {
			case "QueueDoesNotExist", "AWS.SimpleQueueService.NonExistentQueue":
				return false, nil
			}
			return false, err
		}
		if !l.validURL(name, q.QueueUrl) {
			return false, errOwner
		}
		tags, err := l.queues.ListQueueTags(ctx, &sqs.ListQueueTagsInput{QueueUrl: q.QueueUrl})
		if err != nil {
			return true, err
		}
		if tags.Tags[cloudlab.Tag] != l.Run {
			return true, errOwner
		}
		if remove {
			_, err = l.queues.DeleteQueue(ctx, &sqs.DeleteQueueInput{QueueUrl: q.QueueUrl})
		}
		return true, err
	}
}
