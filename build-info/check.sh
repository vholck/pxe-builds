#!/bin/sh
# Checks build.json and settings.json records against the format (README.md of
# the repository, "Build and settings records"). Plain sh, needs jq.
#
#   check.sh [--patches 'COMPONENT[@MODEL]=ROOT:SUB[,SUB...]']... FILE...
#
# A file named settings.json is checked as a settings record, every other file
# as a build record.
#
# --patches compares the "patches" of a component of the build records given
# with the *.patch files on disk: ROOT is a patches directory, each SUB a
# directory below it ("." for ROOT itself). A patch is named by its path below
# ROOT. With @MODEL the component whose "for" lists MODEL is taken. Example:
#
#   check.sh --patches 'U-Boot@rpi5=rpi-uboot-build/patches:.,rpi5' out/build-info/rpi-uboot/build.json
#
# A component whose patches come from more than one ROOT is given once per
# ROOT; the lists are joined.
#
# Exit status: 0 when every record fits, 1 when one does not, 2 on wrong use.

set -u

usage() {
    sed -n '2,20p' "$0" | sed 's/^# \{0,1\}//' >&2
    exit 2
}

command -v jq >/dev/null 2>&1 || { echo "check.sh: jq is not installed" >&2; exit 2; }

specs='[]'
while [ $# -gt 0 ]; do
    case "$1" in
        --patches)
            [ $# -ge 2 ] || usage
            spec=$2
            shift 2
            case "$spec" in *=*:*) ;; *) echo "check.sh: --patches '$spec': not COMPONENT[@MODEL]=ROOT:SUB[,SUB...]" >&2; exit 2 ;; esac
            who=${spec%%=*}
            where=${spec#*=}
            root=${where%:*}
            subs=${where##*:}
            case "$who" in
                *@*) name=${who%@*}; model=${who##*@} ;;
                *) name=$who; model='' ;;
            esac
            list=''
            old_ifs=$IFS
            IFS=,
            for sub in $subs; do
                IFS=$old_ifs
                [ -d "$root/$sub" ] || { echo "check.sh: --patches '$spec': no directory $root/$sub" >&2; exit 2; }
                for f in "$root/$sub"/*.patch; do
                    [ -e "$f" ] || continue
                    if [ "$sub" = . ]; then
                        list="$list${f##*/}
"
                    else
                        list="$list$sub/${f##*/}
"
                    fi
                done
            done
            IFS=$old_ifs
            specs=$(printf '%s' "$list" | jq -c -R -s --argjson all "$specs" --arg name "$name" --arg model "$model" \
                '(split("\n") | map(select(length > 0))) as $e
                 | (first($all | range(length) as $i | select(.[$i].name == $name and .[$i].model == $model) | $i) // null) as $i
                 | if $i == null then $all + [{name: $name, model: $model, expected: $e}]
                   else $all | .[$i].expected += $e end') || exit 2
            ;;
        -h|--help) usage ;;
        --) shift; break ;;
        -*) echo "check.sh: unknown option $1" >&2; usage ;;
        *) break ;;
    esac
done
[ $# -gt 0 ] || usage

# The jq program prints one line per fault.
# shellcheck disable=SC2016  # $names below are jq's, not the shell's
program='
def str: type == "string" and length > 0;
def stamp: type == "string" and test("^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$");
def sha: type == "string" and test("^([0-9a-f]{40}|[0-9a-f]{64})$");
def nm: if type == "object" and (.name | str) then .name else "?" end;

def setting($w):
  if type != "object" then "\($w): not an object"
  else
    (if (.name | str) then empty else "\($w): no \"name\"" end),
    (if has("secret") and .secret != true then "\($w) \(nm): \"secret\" is either true or left out" else empty end),
    (if .secret == true then
       (if has("value") or has("default") then "\($w) \(nm): a secret must not have \"value\" or \"default\"" else empty end),
       (if (.set | type) == "boolean" then empty else "\($w) \(nm): a secret needs \"set\": true or false" end)
     else
       (if (.value | type) == "string" then empty else "\($w) \(nm): no \"value\" (a string; empty is allowed)" end),
       (if (.default | type) == "string" then empty else "\($w) \(nm): no \"default\" (a string; empty is allowed)" end),
       (if has("set") then "\($w) \(nm): \"set\" is only for a secret" else empty end)
     end),
    (if has("effect") and (.effect | str | not) then "\($w) \(nm): \"effect\" is empty or not a string" else empty end)
  end;

def settings:
  if (.settings | type) != "array" then "settings: not a list"
  else
    (.settings | to_entries[] | .key as $i | .value | setting("settings[\($i)]")),
    (.settings | map(select(type == "object") | .name | select(type == "string")) | group_by(.)[]
      | select(length > 1) | "settings: \(.[0]) is listed \(length) times")
  end;

def option($w):
  if type != "object" then "\($w): not an object"
  else
    (if (.name | str) then empty else "\($w): no \"name\"" end),
    (if (.value | type) == "string" then empty else "\($w) \(nm): no \"value\" (a string)" end)
  end;

def component($w):
  if type != "object" then "\($w): not an object"
  else
    "\($w) \(nm)" as $c
    | (if (.name | str) then empty else "\($w): no \"name\"" end),
      (if has("for") and ((.for | type) != "array" or (.for | length) == 0 or (.for | all(str) | not))
       then "\($c): \"for\" is a list of model names with at least one, or is left out" else empty end),
      (if has("source") and (.source | str | not) then "\($c): \"source\" is empty or not a string" else empty end),
      (if has("version") and (.version | str | not) then "\($c): \"version\" is empty or not a string" else empty end),
      (if has("commit") and (.commit | sha | not) then "\($c): \"commit\" is not a full commit id (40 or 64 hex digits)" else empty end),
      (if has("version") or has("commit") then empty else "\($c): neither \"version\" nor \"commit\"" end),
      (if has("built") and (.built | stamp | not) then "\($c): \"built\" is not a time like 2026-01-31T12:00:00Z" else empty end),
      (if (.patches | type) != "array" then "\($c): no \"patches\" list (an empty list means none)"
       elif (.patches | all(str) | not) then "\($c): \"patches\" holds something that is not a file name"
       elif (.patches | unique | length) != (.patches | length) then "\($c): a patch is listed twice"
       else empty end),
      (if (.options | type) != "array" then "\($c): no \"options\" list (an empty list means none)"
       else (.options | to_entries[] | .key as $i | .value | option("\($c) options[\($i)]")) end)
  end;

def common:
  (if .format == 1 then empty else "format: is not 1" end),
  (if (.image | str) then empty else "image: missing or empty" end);

# the same version of a component twice for the same model (or twice without
# "for"). Several versions of one source side by side are allowed: an image
# may carry more than one release.
def twice:
  [ .components[] | select(type == "object" and (.name | str))
    | (.name + (if (.version | type) == "string" then " " + .version else "" end)) as $n
    | (if (.for | type) == "array" then .for[] | select(type == "string") else "" end) | [$n, .] ]
  | group_by(.)[] | select(length > 1)
  | "components: \(.[0][0])\(if .[0][1] != "" then " for \(.[0][1])" else "" end) is listed \(length) times";

def patchspec($s):
  [ .components[] | select(type == "object" and .name == $s.name
      and ($s.model == "" or ((.for // []) | index($s.model) != null))) ] as $found
  | "\($s.name)\(if $s.model != "" then " for \($s.model)" else "" end)" as $c
  | if ($found | length) == 0 then "patches on disk: no component \($c) in the record"
    else $found[] | ((.patches // []) | map(select(type == "string"))) as $have
      | (($s.expected - $have) | if length > 0 then "patches on disk: \($c) does not list \(join(", "))" else empty end),
        (($have - $s.expected) | if length > 0 then "patches on disk: \($c) lists \(join(", ")), which is not among the patch files" else empty end)
    end;

def build:
  common,
  (if (.built_by | type) != "object" then "built_by: missing"
   else
     (if (.built_by.repository | str) then empty else "built_by: no \"repository\" (\"unknown\" when not known)" end),
     (if (.built_by.commit | (sha or . == "unknown")) then empty else "built_by: \"commit\" is neither a full commit id nor \"unknown\"" end),
     (if (.built_by.run | str) then empty else "built_by: no \"run\" (\"by hand\" for a build outside CI)" end)
   end),
  (if (.components | type) != "array" then "components: not a list"
   else
     (.components | to_entries[] | .key as $i | .value | component("components[\($i)]")),
     twice,
     ($specs[] as $s | patchspec($s))
   end),
  (if has("settings") then settings else empty end);

def run:
  common,
  (if (.started | stamp) then empty else "started: is not a time like 2026-01-31T12:00:00Z" end),
  (if has("components") or has("built_by") then "a settings record has no \"components\" and no \"built_by\"" else empty end),
  settings;

if type != "object" then "not a JSON object"
elif $kind == "settings" then run
else build end
'

bad=0
count=0
for file in "$@"; do
    count=$((count + 1))
    kind=build
    [ "${file##*/}" != settings.json ] || kind=settings
    if [ ! -f "$file" ]; then
        echo "$file: no such file" >&2
        bad=$((bad + 1))
        continue
    fi
    use_specs=$specs
    [ "$kind" = build ] || use_specs='[]'
    faults=$(jq -r --arg kind "$kind" --argjson specs "$use_specs" "$program" "$file" 2>&1)
    status=$?
    if [ "$status" -eq 3 ]; then
        echo "check.sh: its own jq program does not compile with this jq: $faults" >&2
        exit 2
    elif [ "$status" -ne 0 ]; then
        echo "$file: not valid JSON: $faults" >&2
        bad=$((bad + 1))
        continue
    fi
    if [ -n "$faults" ]; then
        printf '%s\n' "$faults" | sed "s|^|$file: |" >&2
        bad=$((bad + 1))
    fi
done

if [ "$bad" -gt 0 ]; then
    echo "check.sh: $bad of $count records do not fit the format" >&2
    exit 1
fi
echo "check.sh: $count records fit the format"
