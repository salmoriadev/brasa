// Command awslab manages one bounded storage experiment.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/salmoriadev/brasa/internal/cloudlab"
	"github.com/salmoriadev/brasa/internal/cloudlimit"
	storage "github.com/salmoriadev/brasa/internal/store/aws"
)

func main() {
	if err := run(context.Background(), os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, out io.Writer) error {
	usage := errors.New("usage: awslab check|create|list|destroy -run ID (-moto-endpoint URL -dynamodb-endpoint URL | -aws -account ID -region us-east-1) [-usage FILE]")
	if len(args) == 0 {
		return usage
	}
	// Both must still work after the time for the work and the credits ran out.
	cleanup := args[0] == "destroy" || args[0] == "list"
	if !cleanup && args[0] != "check" && args[0] != "create" {
		return usage
	}
	f := flag.NewFlagSet("awslab", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	var t cloudlab.Target
	f.BoolVar(&t.Live, "aws", false, "explicit live mode")
	f.StringVar(&t.Account, "account", "", "expected AWS account")
	f.StringVar(&t.Region, "region", "", "AWS region")
	f.StringVar(&t.Run, "run", "", "unique run ID")
	f.StringVar(&t.Moto, "moto-endpoint", "", "Moto URL")
	f.StringVar(&t.Dynamo, "dynamodb-endpoint", "", "DynamoDB Local URL")
	path := f.String("usage", "", "write usage and estimated USD to a new file")
	if f.Parse(args[1:]) != nil || f.NArg() != 0 {
		return usage
	}
	if err := t.Validate(); err != nil {
		return err
	}
	s, err := storage.Connect(ctx, t, cleanup)
	if err != nil {
		return err
	}
	l := lab{t, s.S3, s.SQS, s.Dynamo, out}
	switch args[0] {
	case "check":
		if t.Live {
			_, err = fmt.Fprintln(out, "account, region, active Free plan and remaining credits verified")
		} else {
			_, err = fmt.Fprintln(out, "local configuration only, no AWS account checked")
		}
	case "create":
		err = l.create(ctx)
	case "list":
		_, err = l.inspect(ctx, false, out)
	case "destroy":
		err = l.destroy(ctx)
	}
	if *path != "" {
		rows, e := s.Meter.Usage()
		if e == nil {
			e = save(*path, t.Run, rows)
		}
		err = errors.Join(err, e)
	}
	return err
}

func save(path, runID string, rows []cloudlab.Usage) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600) //nolint:gosec // Explicit CLI output. Exclusive creation refuses existing files and symlinks.
	if err != nil {
		return err
	}
	err = json.NewEncoder(f).Encode(struct {
		Run   string           `json:"run"`
		Cost  float64          `json:"cost_usd"`
		Usage []cloudlab.Usage `json:"usage"`
	}{runID, cloudlimit.CostUSD(rows), rows})
	return errors.Join(err, f.Close())
}
