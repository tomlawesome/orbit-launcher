#!/usr/bin/env bash
# Stand-in install.sh for the README's Update picture (#388): asked for a plan
# (--plan) it prints the installer's one `update plan` line for example values
# (the digests are made up) and exits 0; any other run fails, as nothing else
# should run. The folder is the one scripts/readme-screenshot.sh makes.
folder="${ORBIT_README_UPDATE_DIR:-/tmp/orbit}"
case " $* " in
*" --plan "*)
  echo "update plan folder=$folder from=v0.3.10 from-digest=sha256:1111aaaa2222bbbb to=v0.3.11 to-digest=sha256:3333cccc4444dddd backup-dir=$folder/backups needs=1288490188 free=51539607552 rollback-room=yes resume=no"
  exit 0
  ;;
esac
exit 1
