#!/usr/bin/env python3
"""Install the verified-image collector in the current Mac user's GUI session."""
import os
from pathlib import Path
import plistlib
import shutil
import subprocess

home = Path.home()
label = 'xyz.unimich.reclaim-images'
domain = 'gui/' + str(os.getuid())
target = home / '.local/lib/unimich/reclaim-images.py'
target.parent.mkdir(parents=True, exist_ok=True)
for name in ('builder_guard.py', target.name):
    shutil.copyfile(Path(__file__).with_name(name), target.with_name(name))
plist = home / 'Library/LaunchAgents' / (label + '.plist')
plist.parent.mkdir(parents=True, exist_ok=True)
log = str(home / 'Library/Logs' / (label + '.log'))
job = dict(Label=label, RunAtLoad=True, StartInterval=600, ProcessType='Background',
           ProgramArguments=['/usr/bin/python3', str(target), '--apply'],
           EnvironmentVariables={'PATH': str(home / '.local/bin') + ':/usr/bin:/bin:/usr/sbin:/sbin'},
           StandardOutPath=log, StandardErrorPath=log)
plist.write_bytes(plistlib.dumps(job))
if subprocess.run(['launchctl', 'print', domain + '/' + label], stdout=subprocess.DEVNULL,
                  stderr=subprocess.DEVNULL).returncode == 0:
    subprocess.run(['launchctl', 'bootout', domain + '/' + label], check=True)
subprocess.run(['launchctl', 'bootstrap', domain, str(plist)], check=True)
