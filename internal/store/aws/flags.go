package aws

import (
	"errors"
	"flag"

	"github.com/salmoriadev/brasa/internal/cloudlab"
)

// StorageFlags adds lab and legacy emulator flags to the pipeline commands.
func StorageFlags(f *flag.FlagSet, t *cloudlab.Target) {
	f.StringVar(&t.Moto, "moto-endpoint", "", "local S3 and SQS emulator (http://IP:port)")
	f.StringVar(&t.Dynamo, "dynamodb-endpoint", "", "DynamoDB Local (http://IP:port)")
	f.BoolVar(&t.Live, "aws", false, "explicitly enable the live storage lab")
	f.StringVar(&t.Run, "run", "", "existing lab run ID")
	f.StringVar(&t.Account, "account", "", "expected AWS account ID")
	f.StringVar(&t.Region, "region", "", "expected AWS region")
}

// ValidateFlags preserves endpoint-only legacy modes. Even an explicitly
// empty lab option must never fall back to provisioning local storage.
func ValidateFlags(f *flag.FlagSet, t cloudlab.Target) error {
	given := map[string]bool{}
	f.Visit(func(v *flag.Flag) { given[v.Name] = true })
	if !given["run"] && !given["aws"] && !given["account"] && !given["region"] {
		return nil
	}
	if given["test-storage"] || given["profiles"] || t.Live && (given["moto-endpoint"] || given["dynamodb-endpoint"]) || !t.Live && (given["account"] || given["region"]) {
		return errors.New("lab flags cannot be combined with other storage modes")
	}
	return t.Validate()
}
