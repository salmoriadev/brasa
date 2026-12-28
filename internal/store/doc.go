package store

import (
	_ "github.com/aws/aws-sdk-go-v2/config"           // keeps the dependency of issue 12 in go.mod
	_ "github.com/aws/aws-sdk-go-v2/service/dynamodb" // same
)
