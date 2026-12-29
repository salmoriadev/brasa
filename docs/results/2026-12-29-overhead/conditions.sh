#!/usr/bin/env bash
set -eu
date -u +%Y-%m-%dT%H:%M:%SZ
pmset -g batt | sed -E 's/ \(id=[0-9]+\)//'
uptime | sed 's/.*load averages/load averages/'
top -l 2 -s 1 -n 0 | grep 'CPU usage' | tail -1
