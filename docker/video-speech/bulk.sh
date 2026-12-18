#!/bin/bash
# NAS 端单实例。Windows 的工作目录内需有 speech.exe、models 及 CUDA whisper.cpp。
set -euo pipefail
umask 077
: "${SPEECH_WINDOWS:?set the authorized Windows SSH destination}"
: "${SPEECH_KEY:?set the Windows SSH identity path}"
exec 9>bulk.lock
flock -n 9
remote=(ssh -T -i "$SPEECH_KEY" -o BatchMode=yes -o StrictHostKeyChecking=yes -o ConnectTimeout=8 -o ServerAliveInterval=30 -o ServerAliveCountMax=3 "$SPEECH_WINDOWS")
"${remote[@]}" 'cd UnimichSpeech && nvidia-smi --query-gpu=name --format=csv,noheader' | grep -F '4070 Ti' >/dev/null
# 复用一条 SSH 连接，标准输出只传带序号的 WAV，私有 FIFO 只回传 JSON。
# 不设置并发时保留原串行协议，便于回退。
if [[ -n ${SPEECH_PARALLEL:-} ]]; then
 [[ $SPEECH_PARALLEL =~ ^[1-6]$ && ${1:-1} =~ ^[1-9][0-9]{0,7}$ ]] || exit 2
 pipe=$(mktemp -d "$PWD/stream.XXXXXXXX")
 trap 'if [[ -p "$pipe/back" ]]; then unlink "$pipe/back"; fi; rmdir "$pipe"' EXIT
 mkfifo "$pipe/back"
 docker exec -i -e "SPEECH_AUDIO_CACHE=${SPEECH_AUDIO_CACHE:-}" immich_video_speech /speech stream "${1:-1}" <"$pipe/back" |
   "${remote[@]}" "cd UnimichSpeech && speech.exe stream $SPEECH_PARALLEL" >"$pipe/back"
 exit 0
fi
for ((i=0;i<${1:-1};i++)); do
 coproc JOB { docker exec -i immich_video_speech /speech bulk; }
 pid=$JOB_PID
 input=${JOB[1]}
 output=${JOB[0]}
 # 无音轨时进程直接成功退出；连接失败时关闭 stdin，保留历史任务。
 if read -r state <&"$output"; then
  if [[ "$state" == empty ]]; then wait "$pid"; break; fi
  if [[ "$state" == noAudio || "$state" == audioError ]]; then wait "$pid"; continue; fi
  [[ "$state" == ready ]]
  exec 7>&"$input"
  docker exec immich_video_speech cat /tmp/bulk.wav |
    "${remote[@]}" 'cd UnimichSpeech && speech.exe' >&7
  exec 7>&-
 fi
 exec {input}>&-
 wait "$pid"
done
