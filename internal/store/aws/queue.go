package aws

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/aws/aws-sdk-go-v2/service/sqs/types"

	"github.com/salmoriadev/brasa/internal/store"
)

type queue struct {
	client    *sqs.Client
	url, dead *string
	// SQS may accept an old receipt. Refuse it locally even before redelivery.
	mu      sync.Mutex
	expires map[string]time.Time
}

// OpenQueue creates a standard queue and its dead letter queue on the emulator.
func OpenQueue(ctx context.Context, endpoint, name string, attempts int) (store.Queue, error) {
	cfg, err := config(endpoint)
	if err != nil {
		return nil, err
	}
	client := sqs.NewFromConfig(cfg, func(o *sqs.Options) { o.RetryMaxAttempts = 1 })
	// The SDK omits zero visibility on ReceiveMessage, so set it on the DLQ.
	dead, err := client.CreateQueue(ctx, &sqs.CreateQueueInput{QueueName: new(name + "-dead"), Attributes: map[string]string{"VisibilityTimeout": "0"}})
	if err != nil {
		return nil, err
	}
	attrs, err := client.GetQueueAttributes(ctx, &sqs.GetQueueAttributesInput{QueueUrl: dead.QueueUrl, AttributeNames: []types.QueueAttributeName{types.QueueAttributeNameQueueArn}})
	if err != nil {
		return nil, err
	}
	policy, err := json.Marshal(map[string]any{"deadLetterTargetArn": attrs.Attributes["QueueArn"], "maxReceiveCount": attempts})
	if err != nil {
		return nil, err
	}
	main, err := client.CreateQueue(ctx, &sqs.CreateQueueInput{QueueName: &name, Attributes: map[string]string{"RedrivePolicy": string(policy)}})
	if err != nil {
		return nil, err
	}
	return &queue{client: client, url: main.QueueUrl, dead: dead.QueueUrl, expires: make(map[string]time.Time)}, nil
}

func (q *queue) Send(ctx context.Context, m store.Collected) error {
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	_, err = q.client.SendMessage(ctx, &sqs.SendMessageInput{QueueUrl: q.url, MessageBody: new(string(data))})
	return err
}

func seconds(d time.Duration) (int32, error) {
	if d <= 0 || d > 12*time.Hour {
		return 0, errors.New("visibility outside SQS range")
	}
	return int32((d + time.Second - 1) / time.Second), nil //nolint:gosec // bounded above
}

func (q *queue) Receive(ctx context.Context, visibility time.Duration) (store.Delivery, error) {
	var d store.Delivery
	v, err := seconds(visibility)
	if err != nil {
		return d, err
	}
	for {
		// Avoid orphaned long polls when the caller only wants a quick peek.
		wait := int32(20)
		if end, ok := ctx.Deadline(); ok && time.Until(end) < time.Second {
			wait = 0
		}
		until := time.Now().Add(visibility)
		out, err := q.client.ReceiveMessage(ctx, &sqs.ReceiveMessageInput{QueueUrl: q.url, WaitTimeSeconds: wait, VisibilityTimeout: v, MaxNumberOfMessages: 1, MessageSystemAttributeNames: []types.MessageSystemAttributeName{types.MessageSystemAttributeNameApproximateReceiveCount}})
		if err != nil {
			return d, err
		}
		if len(out.Messages) == 0 {
			if wait > 0 {
				continue
			}
			select {
			case <-ctx.Done():
				return d, ctx.Err()
			case <-time.After(200 * time.Millisecond):
				continue
			}
		}
		m := out.Messages[0]
		d.Attempt, err = strconv.Atoi(m.Attributes["ApproximateReceiveCount"])
		if err != nil {
			return d, fmt.Errorf("receive count: %w", err)
		}
		if err = json.Unmarshal([]byte(aws.ToString(m.Body)), &d.Message); err != nil {
			return d, err
		}
		d.Receipt = aws.ToString(m.ReceiptHandle)
		// SQS does not tell us when during the poll visibility started.
		// Renew slow deliveries before handing them to a worker. Anchor both
		// deadlines before sending, never at the time we got the response.
		if time.Until(until) < visibility/2 {
			until = time.Now().Add(visibility)
			_, err = q.client.ChangeMessageVisibility(ctx, &sqs.ChangeMessageVisibilityInput{
				QueueUrl: q.url, ReceiptHandle: &d.Receipt, VisibilityTimeout: v,
			})
			if err != nil {
				return store.Delivery{}, leaseError(err)
			}
			if !time.Now().Before(until) {
				return store.Delivery{}, store.ErrLeaseLost
			}
		}
		q.mu.Lock()
		now := time.Now()
		for receipt, expiry := range q.expires {
			if !now.Before(expiry) {
				delete(q.expires, receipt)
			}
		}
		q.expires[d.Receipt] = until
		q.mu.Unlock()
		return d, nil
	}
}

func (q *queue) Extend(ctx context.Context, receipt string, visibility time.Duration) error {
	v, err := seconds(visibility)
	if err != nil {
		return err
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	now := time.Now()
	if !now.Before(q.expires[receipt]) {
		return store.ErrLeaseLost
	}
	_, err = q.client.ChangeMessageVisibility(ctx, &sqs.ChangeMessageVisibilityInput{QueueUrl: q.url, ReceiptHandle: &receipt, VisibilityTimeout: v})
	if err == nil {
		q.expires[receipt] = now.Add(visibility)
	}
	return leaseError(err)
}

func (q *queue) Ack(ctx context.Context, receipt string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !time.Now().Before(q.expires[receipt]) {
		return store.ErrLeaseLost
	}
	_, err := q.client.DeleteMessage(ctx, &sqs.DeleteMessageInput{QueueUrl: q.url, ReceiptHandle: &receipt})
	if err == nil {
		delete(q.expires, receipt)
	}
	return leaseError(err)
}

func leaseError(err error) error {
	if errors.As(err, new(*types.ReceiptHandleIsInvalid)) || errors.As(err, new(*types.MessageNotInflight)) {
		return store.ErrLeaseLost
	}
	return err
}

// DeadLetters peeks at one SQS batch without hiding or deleting messages.
func (q *queue) DeadLetters(ctx context.Context, limit int) ([]store.Collected, error) {
	if limit <= 0 {
		return nil, nil
	}
	out, err := q.client.ReceiveMessage(ctx, &sqs.ReceiveMessageInput{QueueUrl: q.dead, MaxNumberOfMessages: int32(min(limit, 10)), VisibilityTimeout: 0}) //nolint:gosec // 1..10
	if err != nil {
		return nil, err
	}
	var dead []store.Collected
	for _, m := range out.Messages {
		var c store.Collected
		if err := json.Unmarshal([]byte(aws.ToString(m.Body)), &c); err != nil {
			return nil, err
		}
		dead = append(dead, c)
	}
	return dead, nil
}

const (
	// resendVisibility hides a batch of dead letters while it is sent again.
	resendVisibility = 60
	// resendWait makes SQS ask all its servers, so that an empty answer means
	// that nothing is left, except for what another reader has hidden.
	resendWait = 5
)

// Resend sends a copy first and only then deletes the dead letter. The body is
// copied as it is, also when it is not a valid message.
//
// StartMessageMoveTask of SQS does not take a limit, and runs on its own after
// the command ends.
func (q *queue) Resend(ctx context.Context, limit int) (int, error) {
	n := 0
	for n < limit {
		out, err := q.client.ReceiveMessage(ctx, &sqs.ReceiveMessageInput{
			QueueUrl: q.dead, MaxNumberOfMessages: int32(min(limit-n, 10)), //nolint:gosec // 1..10
			VisibilityTimeout: resendVisibility, WaitTimeSeconds: resendWait,
		})
		if err != nil {
			return n, fmt.Errorf("read dead letters: %w", err)
		}
		if len(out.Messages) == 0 {
			break
		}
		for _, m := range out.Messages {
			if _, err := q.client.SendMessage(ctx, &sqs.SendMessageInput{QueueUrl: q.url, MessageBody: m.Body}); err != nil {
				return n, fmt.Errorf("send again: %w", err)
			}
			n++
			if _, err := q.client.DeleteMessage(ctx, &sqs.DeleteMessageInput{QueueUrl: q.dead, ReceiptHandle: m.ReceiptHandle}); err != nil {
				return n, fmt.Errorf("sent again but still in the dead letters, so it may be delivered twice: %w", err)
			}
		}
	}
	return n, nil
}
