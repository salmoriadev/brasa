package dynamo

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/salmoriadev/brasa/internal/finding"
	"github.com/salmoriadev/brasa/internal/store"
)

// One table holds everything:
//
//	Item        PK                    SK                  Index1PK               Index1SK
//	Finding     FINDING#<fingerprint> META                STATE#<state>#<shard>  <fingerprint>
//	Occurrence  FINDING#<fingerprint> SERVICE#<service>   SERVICE#<service>      <fingerprint>
//	Attempt     FINDING#<fingerprint> ATTEMPT#<id>        -                      -
//	Checks      SERVICE#<service>     CHECKS              -                      -
//	Collection  COLLECTION#<id>       META                -                      -
//
// The index has its own attributes instead of inverting PK and SK. Inverted, the
// META items of the whole table would share one partition, and a slow index
// partition also holds back the writes to the table. Items without these
// attributes stay out of the index. It has only keys, so seeing a finding again
// does not write to it.
const (
	attrPK = "PK"
	attrSK = "SK"
	// IndexName is the global secondary index of the table.
	IndexName   = "Index1"
	attrIndexPK = "Index1PK"
	attrIndexSK = "Index1SK"
	// TTLAttribute has the expiration of collections, in Unix seconds.
	TTLAttribute = "expires_at"

	attrRule         = "finding_rule"
	attrState        = "finding_state"
	attrLeaseOwner   = "lease_owner"
	attrLeaseToken   = "lease_token"
	attrLeaseExpires = "lease_expires"
	attrFinding      = "finding_json"
	attrFirstSeen    = "first_seen"
	attrLastSeen     = "last_seen"
	attrAttempt      = "attempt_json"
	attrWriter       = "writer"

	attrChecked = "checked_"

	metaKey       = "META"
	checksKey     = "CHECKS"
	servicePrefix = "SERVICE#"
	attemptPrefix = "ATTEMPT#"
)

// stateShards spreads each state over several index partitions, because most
// findings are in the same few states. Changing it needs a migration.
const stateShards = 8

type (
	item   = map[string]types.AttributeValue
	text   = types.AttributeValueMemberS
	number = types.AttributeValueMemberN
)

// TableInput describes the table that Findings expects. Local tests create it
// from here; in AWS, Terraform must create the same one and also turn on the
// expiration by TTLAttribute.
func TableInput(table string) *dynamodb.CreateTableInput {
	keys := func(pk, sk string) []types.KeySchemaElement {
		return []types.KeySchemaElement{
			{AttributeName: new(pk), KeyType: types.KeyTypeHash},
			{AttributeName: new(sk), KeyType: types.KeyTypeRange},
		}
	}
	var attributes []types.AttributeDefinition
	for _, name := range []string{attrPK, attrSK, attrIndexPK, attrIndexSK} {
		attributes = append(attributes, types.AttributeDefinition{
			AttributeName: new(name), AttributeType: types.ScalarAttributeTypeS,
		})
	}
	return &dynamodb.CreateTableInput{
		TableName:            new(table),
		AttributeDefinitions: attributes,
		KeySchema:            keys(attrPK, attrSK),
		BillingMode:          types.BillingModePayPerRequest,
		GlobalSecondaryIndexes: []types.GlobalSecondaryIndex{{
			IndexName:  new(IndexName),
			KeySchema:  keys(attrIndexPK, attrIndexSK),
			Projection: &types.Projection{ProjectionType: types.ProjectionTypeKeysOnly},
		}},
	}
}

func findingKey(fingerprint, sk string) item {
	return item{attrPK: &text{Value: "FINDING#" + fingerprint}, attrSK: &text{Value: sk}}
}

func collectionKey(id string) item {
	return item{attrPK: &text{Value: "COLLECTION#" + id}, attrSK: &text{Value: metaKey}}
}

func checksOf(service string) item {
	return item{attrPK: &text{Value: servicePrefix + service}, attrSK: &text{Value: checksKey}}
}

// checkedAttr is the attribute with the last answer of a rule. An expression
// does not accept a hyphen in a name, and no rule has an underscore.
func checkedAttr(rule finding.RuleID) string {
	return attrChecked + strings.ReplaceAll(string(rule), "-", "_")
}

func stateKey(state store.State, shard uint32) string {
	return fmt.Sprintf("STATE#%s#%d", state, shard)
}

func shardOf(fingerprint string) uint32 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(fingerprint)) // It never fails.
	return h.Sum32() % stateShards
}

// moment keeps a time as Unix nanoseconds, which compare as numbers.
func moment(t time.Time) *number {
	return &number{Value: strconv.FormatInt(t.UnixNano(), 10)}
}

func readText(it item, name string) (string, error) {
	v, ok := it[name].(*text)
	if !ok {
		return "", fmt.Errorf("stored item without the text %s", name)
	}
	return v.Value, nil
}

func readMoment(it item, name string) (time.Time, error) {
	v, ok := it[name].(*number)
	if !ok {
		return time.Time{}, fmt.Errorf("stored item without the time %s", name)
	}
	nanos, err := strconv.ParseInt(v.Value, 10, 64)
	if err != nil {
		return time.Time{}, fmt.Errorf("stored time %s: %w", name, err)
	}
	return time.Unix(0, nanos).UTC(), nil
}

func readJSON(it item, name string, v any) error {
	s, err := readText(it, name)
	if err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(s), v); err != nil {
		return fmt.Errorf("stored %s: %w", name, err)
	}
	return nil
}

func readHolding(meta item) (store.Holding, error) {
	state, err := readText(meta, attrState)
	h := store.Holding{State: store.State(state)}
	if err != nil || !h.State.Working() {
		return h, err
	}
	if h.Token, err = readText(meta, attrLeaseToken); err != nil {
		return h, err
	}
	h.ExpiresAt, err = readMoment(meta, attrLeaseExpires)
	return h, err
}

// addTo puts one item of a finding in its record.
func addTo(r *store.Record, it item) error {
	sk, err := readText(it, attrSK)
	if err != nil {
		return err
	}
	switch {
	case sk == metaKey:
		rule, err := readText(it, attrRule)
		if err != nil {
			return err
		}
		state, err := readText(it, attrState)
		if err != nil {
			return err
		}
		r.Rule, r.State = finding.RuleID(rule), store.State(state)
	case strings.HasPrefix(sk, servicePrefix):
		var o store.Occurrence
		if err := readJSON(it, attrFinding, &o.Finding); err != nil {
			return err
		}
		if o.FirstSeen, err = readMoment(it, attrFirstSeen); err != nil {
			return err
		}
		if o.LastSeen, err = readMoment(it, attrLastSeen); err != nil {
			return err
		}
		r.Occurrences = append(r.Occurrences, o)
	case strings.HasPrefix(sk, attemptPrefix):
		var a store.Attempt
		if err := readJSON(it, attrAttempt, &a); err != nil {
			return err
		}
		r.Attempts = append(r.Attempts, a)
	}
	return nil
}
