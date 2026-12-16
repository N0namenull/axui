#!/usr/bin/env bash
# Only the feed repository accepts this deploy key. Never force-push a snapshot.
set -euo pipefail
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
(umask 077; printf '%s\n' "${FEED_DEPLOY_KEY:?}" > "$work/key")
unset FEED_DEPLOY_KEY
printf '%s\n' 'github.com ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl' > "$work/known_hosts"
export GIT_SSH_COMMAND="ssh -o BatchMode=yes -o IdentitiesOnly=yes -i $work/key -o StrictHostKeyChecking=yes -o UserKnownHostsFile=$work/known_hosts"
remote=git@github.com:N0namenull/axui-packages.git
if [[ ${1:-} == --check ]]; then
    git ls-remote --exit-code "$remote" refs/heads/main
    exit 0
fi
site=$RUNNER_TEMP/site
git clone --depth=1 --single-branch --branch main "$remote" "$work/feed"
cd "$work/feed"
for key in axui.pub axui.pem; do cmp "keys/$key" "$site/keys/$key"; done
next=$(<"$site/version.txt")
if [[ -f version.txt ]]; then
    current=$(<version.txt)
    [[ $current =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]
    if [[ $current == "$next" ]]; then
        cmp SHA256SUMS "$site/SHA256SUMS"
        echo 'Release already published.'
        exit 0
    fi
    printf '%s\n%s\n' "$current" "$next" | sort -VC
    rm -rf previous
    mkdir previous
    mv entware openwrt version.txt axui-notices.tar.gz axui-source.tar.gz BUILD_INFO.txt SHA256SUMS previous/
    cp -R keys previous/
fi
cp -R "$site"/. .
git add -A -- .
git -c user.name='github-actions[bot]' -c user.email='41898282+github-actions[bot]@users.noreply.github.com' commit -m "Publish signed AxUI $next feeds"
git push origin HEAD:refs/heads/main
