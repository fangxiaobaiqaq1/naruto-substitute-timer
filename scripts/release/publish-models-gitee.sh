#!/usr/bin/env bash
# Mirror a published independent model release (mYYYY.MM.DD[.N]) to Gitee
# without EVER deleting or pruning historical model versions.
set -euo pipefail

if [[ $# -lt 3 ]]; then
  echo "usage: $0 TAG NOTES_FILE ASSET..." >&2
  exit 2
fi
if [[ -z "${GITEE_TOKEN:-}" ]]; then
  echo "GITEE_TOKEN is required" >&2
  exit 2
fi

tag=$1
notes_file=$2
shift 2
[[ "$tag" =~ ^m[0-9]{4}\.[0-9]{2}\.[0-9]{2}(\.[1-9][0-9]*)?$ ]] || { echo "invalid model tag: $tag" >&2; exit 2; }
[[ -f "$notes_file" ]] || { echo "model release notes not found: $notes_file" >&2; exit 2; }
[[ $# -gt 0 ]] || { echo "at least one model asset is required" >&2; exit 2; }

repository=${GITEE_MODEL_REPOSITORY:-xiaobaiqaq/naruto-substitute-models}
repo_owner=${repository%%/*}
repo_name=${repository#*/}
api="https://gitee.com/api/v5/repos/$repository"
release_name=${GITEE_RELEASE_NAME:-"AI 模型包 $tag"}

tmpdir=$(mktemp -d)
trap 'rm -rf "$tmpdir"' EXIT
auth_header="$tmpdir/authorization.header"
(umask 077 && printf 'Authorization: token %s\n' "$GITEE_TOKEN" > "$auth_header")

request() {
  curl --fail-with-body --silent --show-error --retry 3 --retry-delay 2 \
    --connect-timeout 10 --max-time 120 \
    --noproxy 'gitee.com,foruda.gitee.com' \
    --header 'Accept: application/json' \
    --header "@$auth_header" "$@"
}

ensure_gitee_repo() {
  local code
  code=$(curl --silent --output /dev/null --write-out '%{http_code}' \
    --connect-timeout 10 --max-time 30 \
    --noproxy 'gitee.com' \
    --header 'Accept: application/json' \
    --header "@$auth_header" "$api")
  if [[ "$code" == "200" ]]; then
    return 0
  fi
  if [[ "$code" != "404" ]]; then
    echo "Unexpected HTTP $code probing Gitee repo $repository" >&2
    exit 1
  fi
  echo "Creating public Gitee model repository: $repository"
  local payload
  payload=$(jq -n --arg name "$repo_name" \
    --arg desc "火影忍者手游替身计时器开源端侧 AI 模型独立发布镜像（M0/M1/M3，保留全部历史版本）" \
    --arg home "https://github.com/fangxiaobaiqaq1/naruto-substitute-models" \
    '{name:$name,description:$desc,homepage:$home,private:false,has_issues:false,has_wiki:false,auto_init:false}')
  request --header 'Content-Type: application/json' \
    --data "$payload" "https://gitee.com/api/v5/user/repos" >/dev/null
}

upload_attachment() {
  local resp="$tmpdir/upload.resp"
  if ! request --ipv4 --http1.1 --header 'Expect:' --max-time 900 --retry 1 \
    --speed-limit 1024 --speed-time 60 \
    --output "$resp" \
    --write-out '%{stderr}Gitee model upload: HTTP %{response_code}, sent=%{size_upload}B speed=%{speed_upload}B/s total=%{time_total}s\n' \
    --form "file=@$1" "$api/releases/$release_id/attach_files"; then
    if [[ -s "$resp" ]]; then
      printf 'Gitee model upload error body: %s\n' "$(head -c 512 "$resp")" >&2
    fi
    return 1
  fi
}

ensure_gitee_repo

if [[ -n "${GITEE_MODEL_GIT_DIR:-}" ]]; then
  git_cred() {
    git -C "$GITEE_MODEL_GIT_DIR" -c credential.helper= \
      -c 'credential.helper=!f() { if [ "$1" = get ]; then printf "username=%s\npassword=%s\n" "'"$repo_owner"'" "$GITEE_TOKEN"; fi; }; f' \
      "$@"
  }
  gitee_url="https://gitee.com/$repository.git"
  git_cred push "$gitee_url" "refs/heads/main:refs/heads/main" "refs/tags/$tag:refs/tags/$tag"
fi

max_attachment_bytes=100000000
declare -a upload_assets=()
checksum_asset=''
for asset in "$@"; do
  [[ -f "$asset" ]] || { echo "asset not found: $asset" >&2; exit 1; }
  name=$(basename -- "$asset")
  size=$(wc -c < "$asset")
  if (( size > max_attachment_bytes )); then
    echo "Model artifact exceeds Gitee 100 MB limit: $name ($size bytes)" >&2
    exit 1
  fi
  upload_assets+=("$asset")
  [[ "$name" == "SHA256SUMS.txt" ]] && checksum_asset=$asset
done

notes=$(<"$notes_file")
payload=$(jq -n --arg tag "$tag" --arg name "$release_name" --arg body "$notes" \
  '{tag_name:$tag,name:$name,body:$body,prerelease:false} +
   (if (env.GITEE_TARGET_COMMITISH // "") == "" then {} else {target_commitish:env.GITEE_TARGET_COMMITISH} end)')

release_list=$(request "$api/releases?per_page=100&direction=desc")
release_id=$(jq -r --arg tag "$tag" \
  '.[] | select((.tag_name // .tag) == $tag) | .id // empty' <<<"$release_list" | head -n 1)
release_exists=0
if [[ -z "$release_id" ]]; then
  release_body=$(request --header 'Content-Type: application/json' \
    --data "$payload" "$api/releases")
  release_id=$(jq -r '.id // empty' <<<"$release_body")
else
  release_exists=1
fi
[[ "$release_id" =~ ^[0-9]+$ ]] || { echo "Gitee response did not contain a release id" >&2; exit 1; }

attachments=$(request "$api/releases/$release_id/attach_files?per_page=100")

attachment_id() {
  jq -r --arg name "$1" '
    [.[] | select(.name == $name) | .id] |
    if length == 0 then "" elif length == 1 then .[0] else "duplicate" end' <<<"$attachments"
}

for asset in "${upload_assets[@]}"; do
  name=$(basename -- "$asset")
  existing_id=$(attachment_id "$name")
  [[ "$existing_id" != "duplicate" ]] || { echo "Gitee has duplicate attachments named $name" >&2; exit 1; }
  if [[ -n "$existing_id" ]]; then
    remote_file="$tmpdir/$name.remote"
    request --location --output "$remote_file" "$api/releases/$release_id/attach_files/$existing_id/download"
    local_sha=$(sha256sum "$asset" | awk '{print $1}')
    remote_sha=$(sha256sum "$remote_file" | awk '{print $1}')
    if [[ "$local_sha" != "$remote_sha" ]]; then
      echo "Gitee model attachment differs from local artifact; refusing to overwrite historical model: $name" >&2
      exit 1
    fi
    echo "Gitee model attachment already matches SHA-256: $name"
  fi
done

if (( release_exists )); then
  update_payload=$(jq -n --arg tag "$tag" --arg name "$release_name" --arg body "$notes" \
    '{tag_name:$tag,name:$name,body:$body,prerelease:false}')
  request --request PATCH --header 'Content-Type: application/json' \
    --data "$update_payload" "$api/releases/$release_id" >/dev/null
fi

for asset in "${upload_assets[@]}"; do
  name=$(basename -- "$asset")
  [[ "$name" != "SHA256SUMS.txt" ]] || continue
  existing_id=$(attachment_id "$name")
  [[ -n "$existing_id" ]] && continue
  echo "Uploading $name to Gitee model release $tag"
  upload_attachment "$asset"
done

if [[ -n "$checksum_asset" ]]; then
  existing_id=$(attachment_id "SHA256SUMS.txt")
  if [[ -z "$existing_id" ]]; then
    echo "Uploading SHA256SUMS.txt to Gitee model release $tag"
    upload_attachment "$checksum_asset"
  fi
fi

echo "Gitee model release published (all historical versions preserved): https://gitee.com/$repository/releases/tag/$tag"
