package dynamo

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// fakeServer answers the few operations that this package uses, over HTTP, with
// the subset of the expression language that it needs. It follows the AWS
// documentation, but it is our reading of it: it proves the logic of this
// package, not that DynamoDB behaves the same. That is what the tests with the
// integration tag are for.
type fakeServer struct {
	*httptest.Server
	// pageSize is small, so that every list goes through pagination.
	pageSize int
	// intercept, when set, runs before (done is false) and after each operation.
	// Returning a response sends it in the place of the real one.
	intercept func(op string, done bool) *response

	mu     sync.Mutex
	rows   map[[2]string]row
	tokens map[string]bool
	calls  []call
}

type (
	value = map[string]string // {"S": "text"} or {"N": "1"}
	row   = map[string]value
)

type call struct {
	op   string
	body map[string]any
}

type response struct {
	status int
	body   any
}

// request has the fields of all the operations.
type request struct {
	Key, Item, ExpressionAttributeValues, ExclusiveStartKey row

	ConditionExpression, UpdateExpression, KeyConditionExpression string

	ReturnValuesOnConditionCheckFailure, IndexName, ClientRequestToken string

	ConsistentRead bool
	Limit          int
	TransactItems  []struct{ Put, Update *request }
}

func newFake(t *testing.T) *fakeServer {
	t.Helper()
	f := &fakeServer{pageSize: 2, rows: map[[2]string]row{}, tokens: map[string]bool{}}
	f.Server = httptest.NewServer(f)
	t.Cleanup(f.Close)
	return f
}

func failure(name, message string) *response {
	return &response{http.StatusBadRequest, map[string]any{
		"__type": "com.amazonaws.dynamodb.v20120810#" + name, "message": message,
	}}
}

func invalid(format string, args ...any) *response {
	return failure("ValidationException", fmt.Sprintf(format, args...))
}

func (f *fakeServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	_, op, _ := strings.Cut(r.Header.Get("X-Amz-Target"), ".")
	data, err := io.ReadAll(r.Body)
	var in request
	var body map[string]any
	if err == nil {
		err = json.Unmarshal(data, &in)
	}
	if err == nil {
		err = json.Unmarshal(data, &body)
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call{op, body})
	var out *response
	if f.intercept != nil {
		out = f.intercept(op, false)
	}
	if out == nil {
		out = f.run(op, &in)
		if f.intercept != nil {
			if other := f.intercept(op, true); other != nil {
				out = other
			}
		}
	}
	w.Header().Set("Content-Type", "application/x-amz-json-1.0")
	w.WriteHeader(out.status)
	_ = json.NewEncoder(w).Encode(out.body)
}

func (f *fakeServer) run(op string, in *request) *response {
	switch op {
	case "GetItem":
		out := map[string]any{}
		if stored, ok := f.rows[keyOf(in.Key)]; ok {
			out["Item"] = stored
		}
		return &response{http.StatusOK, out}
	case "PutItem", "UpdateItem":
		updated, bad := f.write(in)
		if bad != nil {
			return bad
		}
		f.rows[keyOf(updated)] = updated
		return &response{http.StatusOK, map[string]any{}}
	case "TransactWriteItems":
		return f.transact(in)
	case "Query":
		return f.query(in)
	}
	return invalid("the fake does not know %s", op)
}

func keyOf(r row) [2]string { return [2]string{r["PK"]["S"], r["SK"]["S"]} }

// write returns the new row without saving it.
func (f *fakeServer) write(in *request) (row, *response) {
	if bad := checkValues(in); bad != nil {
		return nil, bad
	}
	target := in.Item
	if target == nil {
		target = in.Key
	}
	key := keyOf(target)
	if key[0] == "" || key[1] == "" {
		return nil, invalid("empty key")
	}
	stored := f.rows[key]
	if in.ConditionExpression != "" {
		p := &parser{tokens: tokenize(in.ConditionExpression), row: stored, values: in.ExpressionAttributeValues}
		ok := p.or()
		if p.failed || len(p.tokens) > 0 {
			return nil, invalid("condition %q", in.ConditionExpression)
		}
		if !ok {
			bad := failure("ConditionalCheckFailedException", "The conditional request failed")
			if in.ReturnValuesOnConditionCheckFailure == "ALL_OLD" && stored != nil {
				bad.body.(map[string]any)["Item"] = stored
			}
			return nil, bad
		}
	}
	if in.Item != nil {
		return in.Item, nil
	}
	return applyUpdate(in, stored)
}

// checkValues refuses missing and unused values, as DynamoDB does.
func checkValues(in *request) *response {
	used := map[string]bool{}
	for _, token := range tokenize(in.ConditionExpression + " " + in.UpdateExpression + " " + in.KeyConditionExpression) {
		if strings.HasPrefix(token, ":") {
			used[token] = true
		}
	}
	given := slices.Sorted(maps.Keys(in.ExpressionAttributeValues))
	if !slices.Equal(given, slices.Sorted(maps.Keys(used))) {
		return invalid("values given %v, used %v", given, used)
	}
	return nil
}

var (
	tokens         = regexp.MustCompile(`:?\w+|<=|>=|[=<>(),]`)
	nextAssignment = regexp.MustCompile(`, (\w+ =)`)
	assignment     = regexp.MustCompile(`^(\w+) = (?:(:\w+)|if_not_exists\((\w+), (:\w+)\))$`)
)

func tokenize(s string) []string { return tokens.FindAllString(s, -1) }

func applyUpdate(in *request, stored row) (row, *response) {
	updated := maps.Clone(stored)
	if updated == nil {
		updated = maps.Clone(in.Key)
	}
	set, remove, _ := strings.Cut(in.UpdateExpression, " REMOVE ")
	set, ok := strings.CutPrefix(set, "SET ")
	if !ok {
		return nil, invalid("update %q", in.UpdateExpression)
	}
	// The comma inside if_not_exists does not separate assignments.
	for _, one := range strings.Split(nextAssignment.ReplaceAllString(set, ";$1"), ";") {
		m := assignment.FindStringSubmatch(one)
		if m == nil {
			return nil, invalid("assignment %q", one)
		}
		switch {
		case m[2] != "":
			updated[m[1]] = in.ExpressionAttributeValues[m[2]]
		case stored[m[3]] != nil:
			updated[m[1]] = stored[m[3]]
		default:
			updated[m[1]] = in.ExpressionAttributeValues[m[4]]
		}
	}
	for _, name := range tokenize(remove) {
		if name != "," {
			delete(updated, name)
		}
	}
	return updated, nil
}

func (f *fakeServer) transact(in *request) *response {
	if in.ClientRequestToken == "" {
		return invalid("no idempotency token")
	}
	if f.tokens[in.ClientRequestToken] {
		return &response{http.StatusOK, map[string]any{}}
	}
	changed := map[[2]string]row{}
	reasons := []map[string]any{}
	canceled := false
	for _, one := range in.TransactItems {
		write := one.Put
		if write == nil {
			write = one.Update
		}
		updated, bad := f.write(write)
		reason := map[string]any{"Code": "None"}
		if bad != nil {
			body := bad.body.(map[string]any)
			if !strings.HasSuffix(body["__type"].(string), "#ConditionalCheckFailedException") {
				return bad
			}
			canceled = true
			reason = map[string]any{"Code": "ConditionalCheckFailed", "Item": body["Item"]}
		} else if _, twice := changed[keyOf(updated)]; twice {
			return invalid("two operations on one item")
		} else {
			changed[keyOf(updated)] = updated
		}
		reasons = append(reasons, reason)
	}
	if canceled {
		return cancellation(reasons)
	}
	maps.Copy(f.rows, changed)
	f.tokens[in.ClientRequestToken] = true
	return &response{http.StatusOK, map[string]any{}}
}

func cancellation(reasons []map[string]any) *response {
	out := failure("TransactionCanceledException", "Transaction cancelled")
	out.body.(map[string]any)["CancellationReasons"] = reasons
	return out
}

func (f *fakeServer) query(in *request) *response {
	if bad := checkValues(in); bad != nil {
		return bad
	}
	pk, sk := "PK", "SK"
	if in.IndexName != "" {
		if in.IndexName != IndexName || in.ConsistentRead {
			return invalid("an index has no consistent reads")
		}
		pk, sk = attrIndexPK, attrIndexSK
	}
	name, param, ok := strings.Cut(in.KeyConditionExpression, " = ")
	if !ok || name != pk {
		return invalid("key condition %q", in.KeyConditionExpression)
	}
	wanted := in.ExpressionAttributeValues[param]["S"]
	var found []row
	for _, stored := range f.rows {
		// Rows without the attributes of the index are not in it.
		if stored[pk] == nil || stored[sk] == nil || stored[pk]["S"] != wanted {
			continue
		}
		if in.ExclusiveStartKey != nil && stored[sk]["S"] <= in.ExclusiveStartKey[sk]["S"] {
			continue
		}
		if in.IndexName != "" {
			stored = row{"PK": stored["PK"], "SK": stored["SK"], pk: stored[pk], sk: stored[sk]}
		}
		found = append(found, stored)
	}
	slices.SortFunc(found, func(a, b row) int { return strings.Compare(a[sk]["S"], b[sk]["S"]) })
	size := f.pageSize
	if in.Limit > 0 {
		size = min(size, in.Limit)
	}
	out := map[string]any{}
	// As in DynamoDB, a full page has a next one, which may be empty.
	if len(found) >= size {
		found = found[:size]
		last := found[size-1]
		out["LastEvaluatedKey"] = row{"PK": last["PK"], "SK": last["SK"], pk: last[pk], sk: last[sk]}
	}
	out["Items"] = found
	return &response{http.StatusOK, out}
}

// parser evaluates a condition over one row, by recursive descent.
type parser struct {
	tokens []string
	row    row
	values row
	failed bool
}

func (p *parser) next() string {
	if len(p.tokens) == 0 {
		p.failed = true
		return ""
	}
	token := p.tokens[0]
	p.tokens = p.tokens[1:]
	return token
}

func (p *parser) accept(token string) bool {
	if len(p.tokens) > 0 && p.tokens[0] == token {
		p.tokens = p.tokens[1:]
		return true
	}
	return false
}

func (p *parser) expect(token string) { p.failed = !p.accept(token) || p.failed }

func (p *parser) or() bool {
	result := p.and()
	for p.accept("OR") {
		right := p.and()
		result = result || right
	}
	return result
}

func (p *parser) and() bool {
	result := p.term()
	for p.accept("AND") {
		right := p.term()
		result = result && right
	}
	return result
}

func (p *parser) term() bool {
	if p.accept("(") {
		result := p.or()
		p.expect(")")
		return result
	}
	name := p.next()
	if name == "attribute_not_exists" {
		p.expect("(")
		_, ok := p.row[p.next()]
		p.expect(")")
		return !ok
	}
	left, operator := p.row[name], p.next()
	if operator == "IN" {
		p.expect("(")
		found := false
		for {
			found = p.compare(left, "=", p.values[p.next()]) || found
			if !p.accept(",") {
				break
			}
		}
		p.expect(")")
		return found
	}
	return p.compare(left, operator, p.values[p.next()])
}

// compare is false when the attribute is missing or has another type.
func (p *parser) compare(left value, operator string, right value) bool {
	if right == nil {
		p.failed = true
	}
	var order int
	if a, ok := left["S"]; ok {
		b, ok := right["S"]
		if !ok {
			return false
		}
		order = strings.Compare(a, b)
	} else {
		a, errA := strconv.ParseInt(left["N"], 10, 64)
		b, errB := strconv.ParseInt(right["N"], 10, 64)
		if errA != nil || errB != nil {
			return false
		}
		order = int(min(max(a-b, -1), 1))
	}
	switch operator {
	case "=":
		return order == 0
	case "<":
		return order < 0
	case "<=":
		return order <= 0
	case ">":
		return order > 0
	}
	p.failed = true
	return false
}
