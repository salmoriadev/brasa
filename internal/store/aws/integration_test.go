//go:build integration

package aws

import (
	"context"
	"crypto/rand"
	"os"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/salmoriadev/brasa/internal/store"
	"github.com/salmoriadev/brasa/internal/store/storetest"
)

func endpoint(t *testing.T) string {
	t.Helper()
	e := os.Getenv("BRASA_MOTO_ENDPOINT")
	if e == "" {
		t.Skip("BRASA_MOTO_ENDPOINT must point to a disposable Moto server")
	}
	return e
}

func TestProfiles(t *testing.T) {
	e := endpoint(t)
	storetest.TestProfiles(t, func(t *testing.T) storetest.ProfilesEnv {
		bucket := "brasa-" + strings.ToLower(rand.Text())
		p, err := OpenProfiles(t.Context(), e, bucket)
		if err != nil {
			t.Fatal(err)
		}
		return storetest.ProfilesEnv{Profiles: p, Damage: func(id store.ProfileID) {
			_, err := p.(*profiles).client.PutObject(context.Background(), &s3.PutObjectInput{Bucket: &bucket, Key: new(string(id)), Body: strings.NewReader("broken")})
			if err != nil {
				t.Fatal(err)
			}
		}}
	})
}
