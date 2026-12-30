package main

import (
	"context"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/salmoriadev/brasa/internal/cloudlab"
	"github.com/salmoriadev/brasa/internal/store/dynamo"
)

func (l lab) tableInput() *dynamodb.CreateTableInput {
	in := dynamo.TableInput(l.Name())
	in.Tags = []types.Tag{{Key: new(cloudlab.Tag), Value: &l.Run}}
	capUnits := &types.OnDemandThroughput{MaxReadRequestUnits: new(int64(500)), MaxWriteRequestUnits: new(int64(500))}
	in.OnDemandThroughput = capUnits
	in.GlobalSecondaryIndexes[0].OnDemandThroughput = capUnits
	if !l.Live {
		// DynamoDB Local lacks tag APIs. A sparse, always empty local
		// secondary index binds the marker atomically to this table.
		const marker = "BrasaOwnership"
		in.AttributeDefinitions = append(in.AttributeDefinitions, types.AttributeDefinition{AttributeName: new(marker), AttributeType: types.ScalarAttributeTypeS})
		in.LocalSecondaryIndexes = []types.LocalSecondaryIndex{{
			IndexName:  new(cloudlab.Tag + "-" + l.Run),
			KeySchema:  []types.KeySchemaElement{in.KeySchema[0], {AttributeName: new(marker), KeyType: types.KeyTypeRange}},
			Projection: &types.Projection{ProjectionType: types.ProjectionTypeKeysOnly},
		}}
	}
	return in
}

func (l lab) createTable(ctx context.Context) error {
	_, err := l.tables.CreateTable(ctx, l.tableInput())
	if err != nil {
		return err
	}
	return dynamodb.NewTableExistsWaiter(l.tables).Wait(ctx, &dynamodb.DescribeTableInput{TableName: new(l.Name())}, 5*time.Minute)
}

func (l lab) tableOwner(ctx context.Context, t *types.TableDescription) error {
	if t == nil || aws.ToString(t.TableName) != l.Name() {
		return errOwner
	}
	if !l.Live {
		for _, idx := range t.LocalSecondaryIndexes {
			if aws.ToString(idx.IndexName) == cloudlab.Tag+"-"+l.Run {
				return nil
			}
		}
		return errOwner
	}
	if aws.ToString(t.TableArn) != "arn:aws:dynamodb:"+l.Region+":"+l.Account+":table/"+l.Name() {
		return errOwner
	}
	tags, err := l.tables.ListTagsOfResource(ctx, &dynamodb.ListTagsOfResourceInput{ResourceArn: t.TableArn})
	if err != nil {
		return err
	}
	for _, tag := range tags.Tags {
		if aws.ToString(tag.Key) == cloudlab.Tag && aws.ToString(tag.Value) == l.Run {
			return nil
		}
	}
	return errOwner
}

func (l lab) inspectTable(ctx context.Context, remove bool) (bool, error) {
	in := &dynamodb.DescribeTableInput{TableName: new(l.Name())}
	out, err := l.tables.DescribeTable(ctx, in)
	if apiError(err) == "ResourceNotFoundException" {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if remove && out.Table != nil && out.Table.TableStatus == types.TableStatusCreating {
		if err := dynamodb.NewTableExistsWaiter(l.tables).Wait(ctx, in, 5*time.Minute); err != nil {
			return true, err
		}
		out, err = l.tables.DescribeTable(ctx, in)
		if err != nil {
			return true, err
		}
	}
	if err := l.tableOwner(ctx, out.Table); err != nil {
		return true, err
	}
	if remove && out.Table.TableStatus != types.TableStatusDeleting {
		_, err = l.tables.DeleteTable(ctx, &dynamodb.DeleteTableInput{TableName: in.TableName})
	}
	return true, err
}
