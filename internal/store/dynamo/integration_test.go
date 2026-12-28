//go:build integration

package dynamo

import (
	"context"
	"crypto/rand"
	"os"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"

	"github.com/salmoriadev/brasa/internal/store"
	"github.com/salmoriadev/brasa/internal/store/storetest"
)

// endpointVariable has the address of DynamoDB Local. Only an address of this
// machine is accepted.
const endpointVariable = "BRASA_DYNAMODB_ENDPOINT"

func TestContractOnDynamoDBLocal(t *testing.T) {
	endpoint := os.Getenv(endpointVariable)
	if endpoint == "" {
		t.Skipf("DynamoDB was not tested: set %s to the address of DynamoDB Local", endpointVariable)
	}
	storetest.TestFindings(t, func(t *testing.T, now func() time.Time) store.Findings {
		client := localClient(t, endpoint)
		name := "brasa-12-" + rand.Text()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err := client.CreateTable(ctx, TableInput(name)); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if _, err := client.DeleteTable(context.Background(), &dynamodb.DeleteTableInput{TableName: new(name)}); err != nil {
				t.Error(err)
			}
		})
		waiter := dynamodb.NewTableExistsWaiter(client)
		if err := waiter.Wait(ctx, &dynamodb.DescribeTableInput{TableName: new(name)}, 30*time.Second); err != nil {
			t.Fatal(err)
		}
		return NewFindings(client, name, now)
	})
}
