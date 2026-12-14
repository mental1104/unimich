#!/bin/bash
set -euo pipefail
umask 077
cd "$(dirname "$0")"
if [[ -f latest.log ]]; then mv latest.log previous.log; fi
exec > latest.log 2>&1
date -u
exec ./framing-index -limit 1400 -body-limit 500 -workers 1 -vision ./framing-vision -publish
