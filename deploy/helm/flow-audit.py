"""Run inside the disposable Moto pod, using its bundled boto3."""
import collections
import hashlib
import ipaddress
import json
import os
import sys
import time

import boto3
from botocore.config import Config

mode, address = sys.argv[1:]
ip = ipaddress.ip_address(address)
if not ip.is_private or ip.version != 4:
    sys.exit("expected a private DynamoDB Local pod address")

os.environ["AWS_EC2_METADATA_DISABLED"] = "true"


def client(service):
    endpoint = f"http://{ip}:8000" if service == "dynamodb" else "http://127.0.0.1:5000"
    return boto3.client(service, endpoint_url=endpoint, region_name="us-east-1",
                        aws_access_key_id="fake", aws_secret_access_key="fake",
                        config=Config(proxies={}, read_timeout=5, connect_timeout=3,
                                      retries={"max_attempts": 0}))


sqs = client("sqs")


def counts(name):
    url = sqs.get_queue_url(QueueName=name)["QueueUrl"]
    attrs = sqs.get_queue_attributes(QueueUrl=url, AttributeNames=["All"])["Attributes"]
    return [int(attrs["ApproximateNumberOfMessages" + suffix])
            for suffix in ("", "NotVisible", "Delayed")]


if mode == "inflight":
    for _ in range(100):
        if counts("brasa")[1]:
            sys.exit(0)
        time.sleep(0.1)
    sys.exit("no delivery in flight")

events = [json.loads(line) for line in sys.stdin if line.startswith("{")]
sent = [e for e in events if e["msg"] == "collected"]
handled = [e for e in events if e["msg"] == "analyzed"]
expected = {e["id"] for e in sent}
commits = collections.Counter(e["id"] for e in handled if not e["repeated"])
retries = sum(e["attempt"] > 1 for e in handled)
duplicates = sum(n - 1 for n in commits.values())

db = client("dynamodb")
items = [row for page in db.get_paginator("scan").paginate(TableName="brasa", ConsistentRead=True)
         for row in page["Items"]]
recorded = {row["PK"]["S"].removeprefix("COLLECTION#") for row in items
            if row["PK"]["S"].startswith("COLLECTION#")}
occurrences = [json.loads(row["finding_json"]["S"]) for row in items if "finding_json" in row]
keys = {(f["fingerprint"], f["service"]) for f in occurrences}
duplicates += len(occurrences) - len(keys)
lost = expected - recorded
extra = recorded - expected
pending = sum(counts("brasa"))
dead = sum(counts("brasa-dead"))
print(f"sent={len(sent)} recorded={len(recorded)} lost={len(lost)} unexpected={len(extra)} "
      f"duplicates={duplicates} redelivered={retries} pending={pending} dead={dead} "
      f"occurrences={len(keys)}")
if lost or extra or duplicates or pending or dead or len(sent) != len(expected):
    sys.exit(f"collection mismatch: lost={lost}, unexpected={extra}")
if len(sent) < 3 or not retries or set(commits) != expected:
    sys.exit("missing first processing or redelivery after restart")
if not any(f["rule"] == "regex-hot" and f["service"] == "shop/address-intake"
           for f in occurrences):
    sys.exit("expected a recorded regex-hot occurrence under load")
s3 = client("s3")
for event in sent:
    for kind in ("cpu", "heap"):
        key = event[kind]
        data = s3.get_object(Bucket="brasa-profiles", Key=key)["Body"].read()
        if hashlib.sha256(data).hexdigest() != key:
            sys.exit(f"bad {kind} profile for {event['id']}")
# The cluster may take a moment to apply the network policies to a new pod, and
# refuses its connections until then. That is only accepted before the first
# collection. The times are in UTC, in the same format.
first = min(e["time"] for e in sent)
errors = [e for e in events if e.get("level") == "ERROR" or e["msg"] == "fetch failed"
          and not (e["time"] < first and "connection refused" in e["error"])]
if errors:
    sys.exit(f"collection or analysis errors in logs: {errors}")
