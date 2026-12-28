package dynamo

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/salmoriadev/brasa/internal/store"
)

func (s *Findings) exists(ctx context.Context, key item) (bool, error) {
	out, err := s.client.GetItem(ctx, &dynamodb.GetItemInput{
		TableName:            new(s.table),
		Key:                  key,
		ConsistentRead:       new(true),
		ProjectionExpression: new(attrPK),
	})
	if err != nil {
		return false, err
	}
	return len(out.Item) > 0, nil
}

// create puts an item that must not exist yet.
func (s *Findings) create(ctx context.Context, it item) error {
	return retry(ctx, func() error {
		_, err := s.client.PutItem(ctx, &dynamodb.PutItemInput{
			TableName:                           new(s.table),
			Item:                                it,
			ConditionExpression:                 new("attribute_not_exists(PK)"),
			ReturnValuesOnConditionCheckFailure: types.ReturnValuesOnConditionCheckFailureAllOld,
		})
		return err
	})
}

func (s *Findings) update(ctx context.Context, in *dynamodb.UpdateItemInput) error {
	in.TableName = new(s.table)
	in.ReturnValuesOnConditionCheckFailure = types.ReturnValuesOnConditionCheckFailureAllOld
	return retry(ctx, func() error {
		_, err := s.client.UpdateItem(ctx, in)
		return err
	})
}

// indexReader reads the fingerprints under one key of the index, in order.
type indexReader struct {
	pages  *dynamodb.QueryPaginator
	loaded []item
}

// index prepares a reader. A pageSize of 0 leaves it to DynamoDB.
func (s *Findings) index(key string, pageSize int) *indexReader {
	in := &dynamodb.QueryInput{
		TableName:                 new(s.table),
		IndexName:                 new(IndexName),
		KeyConditionExpression:    new("Index1PK = :key"),
		ExpressionAttributeValues: item{":key": &text{Value: key}},
	}
	if pageSize > 0 {
		in.Limit = new(int32(min(pageSize, 1000))) //nolint:gosec // At most 1000.
	}
	return &indexReader{pages: dynamodb.NewQueryPaginator(s.client, in)}
}

// next returns an empty fingerprint at the end.
func (r *indexReader) next(ctx context.Context) (string, error) {
	// A page can be empty without being the last one.
	for len(r.loaded) == 0 {
		if !r.pages.HasMorePages() {
			return "", nil
		}
		page, err := r.pages.NextPage(ctx)
		if err != nil {
			return "", fmt.Errorf("read the index: %w", err)
		}
		r.loaded = page.Items
	}
	it := r.loaded[0]
	r.loaded = r.loaded[1:]
	return readText(it, attrIndexSK)
}

const (
	maxTries   = 6
	firstPause = 20 * time.Millisecond
)

// retry repeats a write that DynamoDB refused because of another one in progress
// or of its capacity. The SDK does not repeat a canceled transaction. Nothing was
// written in these cases, so trying again is safe.
func retry(ctx context.Context, write func() error) error {
	for try := 1; ; try++ {
		err := write()
		if err == nil || try == maxTries || !temporary(err) {
			return err
		}
		pause := firstPause << (try - 1)
		pause = pause/2 + rand.N(pause/2) //nolint:gosec // Only spreads the retries.
		select {
		case <-ctx.Done():
			return errors.Join(ctx.Err(), err)
		case <-time.After(pause):
		}
	}
}

func temporary(err error) bool {
	if errors.As(err, new(*types.TransactionConflictException)) {
		return true
	}
	canceled := (*types.TransactionCanceledException)(nil)
	if !errors.As(err, &canceled) {
		return false
	}
	busy := false
	for _, reason := range canceled.CancellationReasons {
		switch code(reason) {
		case "", "None":
		case "TransactionConflict", "ThrottlingError", "ProvisionedThroughputExceeded":
			busy = true
		default:
			return false
		}
	}
	return busy
}

// refusedByCondition returns the stored item, empty when there is none, if the
// condition of a transaction failed.
func refusedByCondition(err error) (item, bool) {
	canceled := (*types.TransactionCanceledException)(nil)
	if !errors.As(err, &canceled) {
		return nil, false
	}
	i := slices.IndexFunc(canceled.CancellationReasons, func(r types.CancellationReason) bool {
		return code(r) == "ConditionalCheckFailed"
	})
	if i < 0 {
		return nil, false
	}
	return canceled.CancellationReasons[i].Item, true
}

func code(r types.CancellationReason) string {
	if r.Code == nil {
		return ""
	}
	return *r.Code
}

func ignoreCondition(err error) error {
	if errors.As(err, new(*types.ConditionalCheckFailedException)) {
		return nil
	}
	return err
}

// explain turns a refused condition into the error of the contract, using the
// item that DynamoDB found.
func explain(meta item, fingerprint string, check func(store.Holding) error) error {
	if len(meta) == 0 {
		return notFound(fingerprint)
	}
	h, err := readHolding(meta)
	if err != nil {
		return fmt.Errorf("finding %s: %w", fingerprint, err)
	}
	if err := check(h); err != nil {
		return err
	}
	return fmt.Errorf("%w: finding %s", store.ErrConflict, fingerprint)
}

func holds(it item, name, value string) bool {
	v, ok := it[name].(*text)
	return ok && v.Value == value
}

func notFound(fingerprint string) error {
	return fmt.Errorf("%w: finding %q", store.ErrNotFound, fingerprint)
}
