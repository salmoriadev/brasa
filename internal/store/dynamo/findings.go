// Package dynamo keeps findings in DynamoDB.
//
// Leases compare times taken from the clock of each process. Clocks that differ
// make a lease end earlier or later than expected, but two owners can never both
// act: every change also requires the token of the last acquisition.
package dynamo

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/salmoriadev/brasa/internal/finding"
	"github.com/salmoriadev/brasa/internal/store"
)

// collectionLifetime is how long a collection is remembered. It must be longer
// than a queue can keep a message: 14 days in SQS. A repetition after that is
// still harmless, because an occurrence never goes back in time.
const collectionLifetime = 30 * 24 * time.Hour

// Findings is a store.Findings on one DynamoDB table, described by TableInput.
//
// ByService and ByState find the keys in an index that is updated a moment after
// the table. What they return is read from the table and is current, but a very
// recent change can be missing from the list.
type Findings struct {
	client *dynamodb.Client
	table  string
	now    func() time.Time
}

var _ store.Findings = (*Findings)(nil)

// NewFindings uses an existing table and reads the time from now.
func NewFindings(client *dynamodb.Client, table string, now func() time.Time) *Findings {
	return &Findings{client: client, table: table, now: now}
}

// Record implements store.Findings.
//
// Each step can be repeated, and the collection is marked as done only at the
// end. After a crash, the redelivered message goes through all of them again.
// The steps are not one transaction because a finding seen by the whole fleet
// would then have all its services competing for the same item.
func (s *Findings) Record(ctx context.Context, c store.Collected, findings []finding.Finding) (bool, error) {
	findings, err := store.CheckCollection(c, findings)
	if err != nil {
		return false, err
	}
	done, err := s.exists(ctx, collectionKey(c.ID))
	if err != nil {
		return false, fmt.Errorf("look for collection %s: %w", c.ID, err)
	}
	if done {
		return false, nil
	}
	for _, f := range findings {
		if err := s.saveOccurrence(ctx, c, f); err != nil {
			return false, fmt.Errorf("save finding %s: %w", f.Fingerprint, err)
		}
		// The finding comes after its occurrence, so it never shows up empty.
		if err := s.createFinding(ctx, f); err != nil {
			return false, fmt.Errorf("create finding %s: %w", f.Fingerprint, err)
		}
	}
	recorded, err := s.finishCollection(ctx, c)
	if err != nil {
		return false, fmt.Errorf("finish collection %s: %w", c.ID, err)
	}
	return recorded, nil
}

// saveOccurrence keeps the newest finding of a service and the full period in
// which it was seen.
func (s *Findings) saveOccurrence(ctx context.Context, c store.Collected, f finding.Finding) error {
	data, err := json.Marshal(f)
	if err != nil {
		return err
	}
	key := findingKey(f.Fingerprint, servicePrefix+c.Service)
	at := moment(c.CollectedAt)
	err = s.update(ctx, &dynamodb.UpdateItemInput{
		Key: key,
		UpdateExpression: new("SET finding_json = :finding, last_seen = :at, " +
			"first_seen = if_not_exists(first_seen, :at), Index1PK = :service, Index1SK = :fingerprint"),
		ConditionExpression: new("attribute_not_exists(PK) OR last_seen < :at"),
		ExpressionAttributeValues: item{
			":finding":     &text{Value: string(data)},
			":at":          at,
			":service":     &text{Value: servicePrefix + c.Service},
			":fingerprint": &text{Value: f.Fingerprint},
		},
	})
	if !errors.As(err, new(*types.ConditionalCheckFailedException)) {
		return err
	}
	// An older collection arrived late: it can only move the beginning.
	err = s.update(ctx, &dynamodb.UpdateItemInput{
		Key:                       key,
		UpdateExpression:          new("SET first_seen = :at"),
		ConditionExpression:       new("first_seen > :at"),
		ExpressionAttributeValues: item{":at": at},
	})
	return ignoreCondition(err)
}

// createFinding opens a finding that does not exist yet. It looks first, because
// a refused write costs as much as a write, always on the same popular items.
func (s *Findings) createFinding(ctx context.Context, f finding.Finding) error {
	it := findingKey(f.Fingerprint, metaKey)
	found, err := s.exists(ctx, it)
	if err != nil || found {
		return err
	}
	it[attrRule] = &text{Value: string(f.Rule)}
	it[attrState] = &text{Value: string(store.StateOpen)}
	it[attrIndexPK] = &text{Value: stateKey(store.StateOpen, shardOf(f.Fingerprint))}
	it[attrIndexSK] = &text{Value: f.Fingerprint}
	return ignoreCondition(s.create(ctx, it))
}

// finishCollection marks a collection as done. Of several consumers with the
// same message, only one gets true.
func (s *Findings) finishCollection(ctx context.Context, c store.Collected) (bool, error) {
	writer := rand.Text()
	it := collectionKey(c.ID)
	it[attrWriter] = &text{Value: writer}
	it[TTLAttribute] = &number{Value: strconv.FormatInt(s.now().Add(collectionLifetime).Unix(), 10)}
	err := s.create(ctx, it)
	if refused := (*types.ConditionalCheckFailedException)(nil); errors.As(err, &refused) {
		// The SDK repeats a write whose answer was lost, and finds its own item.
		return holds(refused.Item, attrWriter, writer), nil
	}
	return err == nil, err
}

// SaveChecks implements store.Findings. It takes one write, unless a collection
// arrives out of order: then each rule may have another time, and goes alone.
func (s *Findings) SaveChecks(ctx context.Context, c store.Collected, rules []finding.RuleID) error {
	if err := store.CheckRules(c, rules); err != nil || len(rules) == 0 {
		return err
	}
	save := func(rules []finding.RuleID) error {
		var set, condition []string
		for _, rule := range rules {
			name := checkedAttr(rule)
			set = append(set, name+" = :at")
			condition = append(condition, "(attribute_not_exists("+name+") OR "+name+" < :at)")
		}
		return s.update(ctx, &dynamodb.UpdateItemInput{
			Key:                       checksOf(c.Service),
			UpdateExpression:          new("SET " + strings.Join(set, ", ")),
			ConditionExpression:       new(strings.Join(condition, " AND ")),
			ExpressionAttributeValues: item{":at": moment(c.CollectedAt)},
		})
	}
	// Twice the same name is not a valid expression.
	rules = slices.Compact(slices.Sorted(slices.Values(rules)))
	err := save(rules)
	if !errors.As(err, new(*types.ConditionalCheckFailedException)) {
		return err
	}
	for _, rule := range rules {
		if err := ignoreCondition(save([]finding.RuleID{rule})); err != nil {
			return err
		}
	}
	return nil
}

// Checks implements store.Findings.
func (s *Findings) Checks(ctx context.Context, service string) (map[finding.RuleID]time.Time, error) {
	out, err := s.client.GetItem(ctx, &dynamodb.GetItemInput{
		TableName: new(s.table), Key: checksOf(service), ConsistentRead: new(true),
	})
	if err != nil {
		return nil, fmt.Errorf("get the checks of a service: %w", err)
	}
	checks := map[finding.RuleID]time.Time{}
	for name := range out.Item {
		rule, ok := strings.CutPrefix(name, attrChecked)
		if !ok {
			continue
		}
		at, err := readMoment(out.Item, name)
		if err != nil {
			return nil, err
		}
		checks[finding.RuleID(strings.ReplaceAll(rule, "_", "-"))] = at
	}
	return checks, nil
}

// Get implements store.Findings.
func (s *Findings) Get(ctx context.Context, fingerprint string) (store.Record, error) {
	r := store.Record{Fingerprint: fingerprint}
	pages := dynamodb.NewQueryPaginator(s.client, &dynamodb.QueryInput{
		TableName:                 new(s.table),
		KeyConditionExpression:    new("PK = :pk"),
		ExpressionAttributeValues: item{":pk": findingKey(fingerprint, metaKey)[attrPK]},
		ConsistentRead:            new(true),
	})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return store.Record{}, fmt.Errorf("get finding %q: %w", fingerprint, err)
		}
		for _, it := range page.Items {
			if err := addTo(&r, it); err != nil {
				return store.Record{}, fmt.Errorf("get finding %q: %w", fingerprint, err)
			}
		}
	}
	// Occurrences without the finding are a collection that is not finished.
	if r.State == "" {
		return store.Record{}, notFound(fingerprint)
	}
	store.SortAttempts(r.Attempts)
	return r, nil
}

// ByService implements store.Findings.
func (s *Findings) ByService(ctx context.Context, service string) ([]store.Record, error) {
	var records []store.Record
	entries := s.index(servicePrefix+service, 0)
	for {
		fingerprint, err := entries.next(ctx)
		if err != nil || fingerprint == "" {
			return records, err
		}
		r, err := s.Get(ctx, fingerprint)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		records = append(records, r)
	}
}

// ByState implements store.Findings. It merges the shards of the state, which
// are already ordered.
func (s *Findings) ByState(ctx context.Context, state store.State, limit int) ([]store.Record, error) {
	if limit <= 0 {
		return nil, nil
	}
	type head struct {
		fingerprint string
		entries     *indexReader
	}
	var heads []head
	advance := func(entries *indexReader) error {
		fingerprint, err := entries.next(ctx)
		if err == nil && fingerprint != "" {
			heads = append(heads, head{fingerprint, entries})
		}
		return err
	}
	for shard := range uint32(stateShards) {
		if err := advance(s.index(stateKey(state, shard), limit)); err != nil {
			return nil, err
		}
	}
	var records []store.Record
	for len(heads) > 0 && len(records) < limit {
		first := slices.MinFunc(heads, func(a, b head) int { return cmp.Compare(a.fingerprint, b.fingerprint) })
		heads = slices.DeleteFunc(heads, func(h head) bool { return h == first })
		r, err := s.Get(ctx, first.fingerprint)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
		// The index can still show the previous state.
		if err == nil && r.State == state {
			records = append(records, r)
		}
		if err := advance(first.entries); err != nil {
			return nil, err
		}
	}
	return records, nil
}

// Acquire implements store.Findings.
func (s *Findings) Acquire(ctx context.Context, fingerprint, owner string, ttl time.Duration) (store.Lease, error) {
	if err := store.CheckAcquire(owner, ttl); err != nil {
		return store.Lease{}, err
	}
	now := s.time()
	l := store.Lease{
		Fingerprint: fingerprint, Owner: owner, State: store.StateProposing,
		Token: rand.Text(), ExpiresAt: now.Add(ttl),
	}
	err := s.update(ctx, &dynamodb.UpdateItemInput{
		Key: findingKey(fingerprint, metaKey),
		UpdateExpression: new("SET finding_state = :proposing, Index1PK = :index, " +
			"lease_owner = :owner, lease_token = :token, lease_expires = :expires"),
		ConditionExpression: new("finding_state IN (:open, :failed) OR " +
			"(finding_state IN (:proposing, :verifying) AND lease_expires <= :now)"),
		ExpressionAttributeValues: item{
			":open":      &text{Value: string(store.StateOpen)},
			":failed":    &text{Value: string(store.StateFailed)},
			":proposing": &text{Value: string(store.StateProposing)},
			":verifying": &text{Value: string(store.StateVerifying)},
			":index":     &text{Value: stateKey(store.StateProposing, shardOf(fingerprint))},
			":owner":     &text{Value: owner},
			":token":     &text{Value: l.Token},
			":expires":   moment(l.ExpiresAt),
			":now":       moment(now),
		},
	})
	if refused := (*types.ConditionalCheckFailedException)(nil); errors.As(err, &refused) {
		// The SDK repeats a write whose answer was lost, and finds its own lease.
		if holds(refused.Item, attrLeaseToken, l.Token) {
			return l, nil
		}
		return store.Lease{}, explain(refused.Item, fingerprint, func(h store.Holding) error {
			return h.CheckAvailable(fingerprint, now)
		})
	}
	if err != nil {
		return store.Lease{}, fmt.Errorf("acquire finding %s: %w", fingerprint, err)
	}
	return l, nil
}

// leaseCondition is true while a lease gives the right to act.
const leaseCondition = "finding_state = :state AND lease_token = :token AND lease_expires > :now"

func leaseValues(l store.Lease, now time.Time) item {
	return item{
		":state": &text{Value: string(l.State)},
		":token": &text{Value: l.Token},
		":now":   moment(now),
	}
}

// Renew implements store.Findings.
func (s *Findings) Renew(ctx context.Context, l store.Lease, ttl time.Duration) (store.Lease, error) {
	if err := store.CheckDuration(ttl); err != nil {
		return store.Lease{}, err
	}
	now := s.time()
	expires := now.Add(ttl)
	values := leaseValues(l, now)
	values[":expires"] = moment(expires)
	err := s.update(ctx, &dynamodb.UpdateItemInput{
		Key:                       findingKey(l.Fingerprint, metaKey),
		UpdateExpression:          new("SET lease_expires = :expires"),
		ConditionExpression:       new(leaseCondition),
		ExpressionAttributeValues: values,
	})
	if refused := (*types.ConditionalCheckFailedException)(nil); errors.As(err, &refused) {
		return store.Lease{}, explain(refused.Item, l.Fingerprint, func(h store.Holding) error {
			return h.Check(l, now)
		})
	}
	if err != nil {
		return store.Lease{}, fmt.Errorf("renew the lease of finding %s: %w", l.Fingerprint, err)
	}
	l.ExpiresAt = expires
	return l, nil
}

// Move implements store.Findings. An attempt with a known identifier replaces
// the earlier one, so that its fate can be added later.
//
// It is a transaction even without an attempt: the SDK sends an idempotency
// token with it, so repeating a request whose answer was lost is not a conflict.
func (s *Findings) Move(ctx context.Context, l store.Lease, to store.State, attempt *store.Attempt) (store.Lease, error) {
	if err := store.CheckMove(l, to, attempt); err != nil {
		return store.Lease{}, err
	}
	now := s.time()
	values := leaseValues(l, now)
	values[":to"] = &text{Value: string(to)}
	values[":index"] = &text{Value: stateKey(to, shardOf(l.Fingerprint))}
	update := "SET finding_state = :to, Index1PK = :index"
	if !to.Working() {
		update += " REMOVE lease_owner, lease_token, lease_expires"
	}
	writes := []types.TransactWriteItem{{Update: &types.Update{
		TableName:                           new(s.table),
		Key:                                 findingKey(l.Fingerprint, metaKey),
		UpdateExpression:                    new(update),
		ConditionExpression:                 new(leaseCondition),
		ExpressionAttributeValues:           values,
		ReturnValuesOnConditionCheckFailure: types.ReturnValuesOnConditionCheckFailureAllOld,
	}}}
	if attempt != nil {
		a := *attempt
		a.At = a.At.UTC()
		data, err := json.Marshal(a)
		if err != nil {
			return store.Lease{}, err
		}
		it := findingKey(l.Fingerprint, attemptPrefix+a.ID)
		it[attrAttempt] = &text{Value: string(data)}
		writes = append(writes, types.TransactWriteItem{Put: &types.Put{TableName: new(s.table), Item: it}})
	}
	err := retry(ctx, func() error {
		_, err := s.client.TransactWriteItems(ctx, &dynamodb.TransactWriteItemsInput{TransactItems: writes})
		return err
	})
	if refused, ok := refusedByCondition(err); ok {
		return store.Lease{}, explain(refused, l.Fingerprint, func(h store.Holding) error {
			return h.Check(l, now)
		})
	}
	if err != nil {
		return store.Lease{}, fmt.Errorf("move finding %s to %s: %w", l.Fingerprint, to, err)
	}
	l.State = to
	if !to.Working() {
		l.Token, l.ExpiresAt = "", time.Time{}
	}
	return l, nil
}

// time drops the monotonic clock, which has no meaning in a stored time.
func (s *Findings) time() time.Time { return s.now().Round(0).UTC() }
