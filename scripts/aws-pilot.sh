#!/usr/bin/env bash
# Run from this checkout. Python's process groups let a timeout or Ctrl+C
# stop the entire workload before cleanup, including crash-test children.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"
export DOCKER_CONTEXT=colima-brasa
exec python3 - "$@" <<'PY'
import argparse
import json
import os
import re
from pathlib import Path
import secrets
import signal
import subprocess
import sys
import tempfile
import time

parser = argparse.ArgumentParser()
parser.add_argument("services", choices=("10", "1000"))
parser.add_argument("output", type=Path)
parser.add_argument("--aws", action="store_true")
parser.add_argument("--account")
parser.add_argument("--region")
parser.add_argument("--run")
parser.add_argument("--timeout", type=int, default=2700, help="work deadline in seconds, at most 2700")
args = parser.parse_args()
if not 1 <= args.timeout <= 2700:
    parser.error("invalid work timeout")
if args.aws:
    if not (args.account and args.account.isascii() and args.account.isdigit()
            and len(args.account) == 12 and args.region == "us-east-1"
            and re.fullmatch("[0-9a-f]{16}",args.run or "")):
        parser.error("--aws requires --account, --region us-east-1 and a fresh --run ID")
elif args.account is not None or args.region is not None or args.run is not None:
    parser.error("account and region require explicit --aws")

os.umask(0o077)
out = args.output.absolute()
out.mkdir(parents=True)
run = args.run or secrets.token_hex(8)
flags = ["-run", run]
env = {k:v for k,v in os.environ.items() if not k.startswith("AWS_")}
session = env.copy()
if args.aws:
    if (Path.home()/".brasa"/"runs"/run).exists():
        parser.error("do not reuse a run ID, use destroy for recovery")
    flags += ["-aws", "-account", args.account, "-region", args.region]
    for key in ["AWS_ACCESS_KEY_ID","AWS_SECRET_ACCESS_KEY","AWS_SESSION_TOKEN"]:
        if not os.environ.get(key):
            parser.error("temporary session missing")
        session[key] = os.environ[key]
    print("Recovery: go run ./cmd/awslab destroy -aws -account ACCOUNT -region us-east-1 -run",run,flush=True)

def interrupted(signum, frame):
    raise SystemExit(128 + signum)

def execute(cmd, seconds, log=None, authenticated=False):
    if seconds <= 0:
        raise SystemExit("work deadline reached")
    with subprocess.Popen(cmd, stdout=log, env=session if authenticated else env,
                          start_new_session=True) as proc:
        try:
            result = proc.wait(timeout=seconds)
        except BaseException as failure:
            try:
                os.killpg(proc.pid,signal.SIGKILL)
            except ProcessLookupError:
                pass
            proc.wait()
            if isinstance(failure,subprocess.TimeoutExpired):
                raise SystemExit("command deadline reached") from None
            raise
        if result:
            raise SystemExit(result)

def local(image, port, cid, *extra):
    execute(["docker","run","--pull","never","-d","--cidfile",cid,
             "-p","127.0.0.1::"+port,image,*extra],60,subprocess.DEVNULL)
    ident = cid.read_text().strip()
    print("Local recovery: docker rm -fv", ident, flush=True)
    address = subprocess.check_output(["docker","port",ident,port],env=env,text=True).strip()
    url = "http://" + address
    execute(["curl","--noproxy","*","-sS","--retry","15","--retry-all-errors",
             "--retry-delay","1","--max-time","3",url+("/moto-api/" if port=="5000" else "")],
             75,subprocess.DEVNULL)
    return url

for sig in (signal.SIGTERM,signal.SIGINT,signal.SIGHUP):
    signal.signal(sig,interrupted)
with tempfile.TemporaryDirectory() as tmp:
    lab, load = Path(tmp)/"awslab", Path(tmp)/"load"
    execute(["go","build","-o",lab,"./cmd/awslab"],300)
    execute(["go","build","-o",load,"./test/load"],300)
    ids = [Path(tmp)/"moto",Path(tmp)/"dynamo"]
    started = False
    try:
        if not args.aws:
            flags += ["-moto-endpoint",local("motoserver/moto:5.2.7","5000",ids[0]),
                      "-dynamodb-endpoint",local("amazon/dynamodb-local:latest","8000",ids[1],
                                                "-jar","DynamoDBLocal.jar","-inMemory","-sharedDb")]
        with (out/"conditions.txt").open("x") as f:
            print("run",run,"simulated services",args.services,"live",args.aws,file=f,flush=True)
            execute(["git","rev-parse","HEAD"],10,f)
            execute(["go","version"],10,f)
            if not args.aws:
                execute(["docker","image","inspect","--format","{{.Id}}",
                         "motoserver/moto:5.2.7","amazon/dynamodb-local:latest"],15,f)
        start = time.monotonic()
        with (out/"setup.txt").open("x") as f:
            execute([lab,"check",*flags],min(args.timeout,90),f,True)
            started = True
            execute([lab,"create",*flags],min(300, max(0,args.timeout-(time.monotonic()-start))),f,True)
        with (out/"report.txt").open("x") as f:
            execute([load,*flags,"-services",args.services,"-details",out/"details.csv",
                     *([] if args.aws else ["-kill-processes"])],
                     max(0,args.timeout-(time.monotonic()-start)),f,True)
        print((out/"report.txt").read_text(),flush=True)
    finally:
        for sig in (signal.SIGTERM,signal.SIGINT,signal.SIGHUP):
            signal.signal(sig,signal.SIG_IGN)
        try:
            if started:
                with (out/"cleanup.txt").open("x") as f:
                    execute([lab,"destroy",*flags,"-usage",out/"usage.json"],1800,f,True)
                print((out/"cleanup.txt").read_text(),flush=True)
                totals = {}
                usage = json.loads((out/"usage.json").read_text())
                for row in usage["usage"]:
                    stats = totals.setdefault(row["Service"],[0,0])
                    stats[0] += row["RoundTrips"]
                    stats[1] += row["RTT"]
                with (out/"latency.csv").open("x") as f:
                    print("service,attempts_with_timing,mean_ms_until_headers_or_error",file=f)
                    for service,(n,ns) in sorted(totals.items()):
                        print(service,n,ns/n/1e6 if n else "",sep=",",file=f)
                print("Estimated USD",usage["cost_usd"])
        finally:
            failures = []
            for cid in ids:
                if cid.exists() and cid.read_text().strip():
                    try:
                        execute(["docker","rm","-fv",cid.read_text().strip()],60,subprocess.DEVNULL)
                    except (SystemExit,subprocess.TimeoutExpired):
                        failures.append(cid.name)
            if failures:
                raise SystemExit("failed to remove: "+str(failures))
PY
