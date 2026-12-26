#!/bin/bash
# Lodestar persona walkthrough: drives every persona's proof by curl through real
# sessions (login, cookies, XSRF: the served stack, not the test router), plus the droid
# channel under its bearer token and the client portal under its own prefix through the
# simulated directory. Prints PASS/FAIL per check and a summary line, and exits 1 when
# a check failed.
#
# Run it against a FRESHLY bootstrapped stack (overmind start, or the Procfile's spanner,
# firestore and server commands, the server under -tags skipAuth) with the .envrc
# variables exported here too (APP_DROIDS_API_KEY opens the droid channel). Without the
# Firestore emulator the live pages are skipped and the second instance never starts.
# Each simulated directory's sign-in names its person, and the client's roles, in the
# login route's address, as a script does in a development build. Single-shot: several
# checks move workflow state, so a rerun needs a fresh bootstrap: a new emulator, or
# `go run -tags skipAuth ./cmd/bootstrap -reset` against a database that already carries
# the schema (the real instance case; README, "Running against a real Spanner instance"),
# run with the server stopped and the server started again after it. The overdue flip
# waits for the seeded three-minute mission unless LODESTAR_SKIP_FLIP=1.
#
# Each person of the crew signs in the way they sign in: the seven whom the bootstrap's
# file gives a password (cmd/bootstrap/users.json) with it, and everyone else through the
# persona sign-in, as a developer's click on its button does (login). LODESTAR_LOG names
# the file the server's output goes to. Every password sign-in waits for a sign-in code
# the crew auth mails (auth.RequireSecondFactor), and in development the mail is the log,
# so the walkthrough reads each code there as a person reads their mail.
# Keep the output in a file when starting the stack: overmind start 2>&1 | tee stack.log,
# then LODESTAR_LOG=stack.log ./walkthrough.sh.
#
# Demonstrates: walkthrough.
set -u
LOG=${LODESTAR_LOG:-}
if [ -z "$LOG" ] || [ ! -r "$LOG" ]; then
  echo "walkthrough: LODESTAR_LOG must name the file the server's output goes to: every password sign-in waits for a mailed sign-in code, and in development the mail is the log (overmind start 2>&1 | tee stack.log)" >&2
  exit 2
fi
S=$(mktemp -d)
SECOND_PID=   # the second server process the feature flags section starts and the one-channel and charted-sector sections reuse, killed with the run
trap '[ -n "$SECOND_PID" ] && kill "$SECOND_PID" 2>/dev/null; rm -rf "$S"' EXIT
B=${LODESTAR_URL:-http://127.0.0.1:${PORT:-8090}}
# Each browser outlet's API sits under its application's mount path.
API=$B/console/api
PORTAL=$B/portal/api
DROIDS=$B/droids
KEY=${APP_DROIDS_API_KEY:-}
fails=0
# The bootstrap's file of the crew and the persona sign-in's cast, beside this script.
USERS_FILE=$(dirname "$0")/cmd/bootstrap/users.json
CAST_FILE=$(dirname "$0")/pkg/auth/crew/cast.json
# The crew whom the bootstrap's file gives a password: they sign in with it, and everyone
# else of the crew through the persona sign-in.
PASSWORD_CREW=$(python3 -c 'import json, sys; print(" ".join(u["user"] for u in json.load(open(sys.argv[1]))["users"] if u.get("password")))' "$USERS_FILE")

keeps_password() { # keeps_password <persona>: whether the bootstrap's file gives the persona a password
  case " $PASSWORD_CREW " in *" $1 "*) return 0 ;; esac
  return 1
}

login() { # login <persona>: the persona signed in on the console the way they sign in: the crew's password method for the crew who keep a password, the persona sign-in for everyone else
  local p=$1
  if ! keeps_password "$p"; then
    login_persona "$p"
    return
  fi
  rm -f "$S/$p.jar"
  # The sign-in's POST sits behind the XSRF guard like every POST: the session read primes
  # the auth's XSRF cookie (-L follows its 307 set-and-retry; -c saves the jar), and the
  # POST echoes the token in the header, as the browser does.
  curl -s -L -c "$S/$p.jar" -b "$S/$p.jar" -o /dev/null "$API/user/session"
  curl -s -c "$S/$p.jar" -b "$S/$p.jar" -o /dev/null -H "X-XSRF-TOKEN: $(xsrf "$p")" -H 'Content-Type: application/json' \
    -d "{\"username\":\"$p\",\"password\":\"follow-the-lodestar-home\"}" "$API/user/password/login"
  second_factor "$p" "$API" "$p@fleet.example" "$LOG"
}

# A code comes in one of two mails: the code an account signs in with, and the code that
# accepts an invitation, which says so. Both end their subject with the code.
CODE_SUBJECT='Your (Lodestar sign-in code|code to accept your invitation to Lodestar) is'

codes_mailed() { # codes_mailed <address> <log>: how many codes the log holds for the address, a sign-in's or an invitation's
  grep -acE "mail \(not sent\) to $1, subject \"$CODE_SUBJECT" "$2"
}

invitation_mailed() { # invitation_mailed <address> <log>: the last invitation the auths mailed to the address, its line of the log and the lines of its text
  # In development the mail is the log, so the walkthrough reads an invitation there as a
  # person reads their mail: the message is the line that names the address and the
  # subject, then the twelve lines of its text, the link among them.
  local address=$1 log=$2
  for _ in $(seq 1 100); do grep -aq "mail (not sent) to $address, subject \"You are invited to" "$log" && break; sleep 0.1; done
  grep -a -A 12 "mail (not sent) to $address, subject \"You are invited to" "$log" | tail -13
}

mailed_tokens_only_in_mail() { # mailed_tokens_only_in_mail <log>: for each kind of link the server mailed, PASS when no line of the log holds one of its tokens but the mail that carried it, FAIL counting the kind; then PASS when the four links the walkthrough followed are among them
  # A mailed link is the login page's address, #, the kind, = and the token: invitation,
  # verify, signUp, reset or address. A request line that held a token (a query, a path)
  # would put it in every log the request passes through. A token is outside its mail
  # where a line holds it and not #<kind>=<token>. The tokens and the lines that hold
  # them are never printed.
  local log=$1 pairs kind token n m lines outside expected missing=0
  pairs=$(grep -aoE '#(invitation|verify|signUp|reset|address)=[A-Za-z0-9_-]+' "$log" | sort -u)
  for kind in invitation verify signUp reset address; do
    n=0 m=0 lines=
    while IFS= read -r token; do
      [ -n "$token" ] || continue
      n=$((n + 1))
      outside=$(grep -anF -- "$token" "$log" | grep -avF -- "#$kind=$token" | cut -d: -f1)
      if [ -n "$outside" ]; then
        m=$((m + 1))
        lines="$lines$outside"$'\n'
      fi
    done < <(printf '%s\n' "$pairs" | grep -a "^#$kind=" | cut -d= -f2-)
    [ "$n" -gt 0 ] || continue
    if [ "$m" -eq 0 ]; then
      echo "PASS  the $n $kind link(s) the server mailed: each token is in the server's log only where its mail is, and no request line holds one"
    else
      echo "FAIL  the $kind links the server mailed: $m of $n token(s) are in the server's log outside the mail, in $(printf '%s' "$lines" | sort -u | grep -c .) line(s)"; fails=$((fails + 1))
    fi
  done
  for expected in "invitation=${DAWN_TOKEN:-}" "invitation=${FLINT_TOKEN:-}" "invitation=${GUS_TOKEN:-}" "verify=${ROOKIE_TOKEN:-}"; do
    if [ -z "${expected#*=}" ] || ! printf '%s\n' "$pairs" | grep -aqxF -- "#$expected"; then
      missing=$((missing + 1))
    fi
  done
  if [ "$missing" -eq 0 ]; then
    echo "PASS  the four links the walkthrough followed (three invitations and one address confirmation) are among them"
  else
    echo "FAIL  the four links the walkthrough followed are among them: $missing of 4 were not found as a mailed link in the server's log"; fails=$((fails + 1))
  fi
}

second_factor() { # second_factor <persona> <api> <address> <log>: the sign-in code a sign-in waits for
  # A sign-in the auth's rule holds for a second factor answers no session until the code
  # mailed to the person is entered. A persona holds no address until they give one at the
  # step, so the first sign-in gives it and later ones ask for a code at the address on
  # file; the code is read from the server's log, which is the mail in development. A
  # sign-in that waits for nothing (a directory that attests for its people) is left as it is.
  local p=$1 api=$2 address=$3 log=$4 pending before code
  pending=$(curl -s -c "$S/$p.jar" -b "$S/$p.jar" "$api/user/pending")
  case "$pending" in *'"reason":"mfa"'*) ;; *) return 0 ;; esac
  before=$(codes_mailed "$address" "$log")
  case "$pending" in
    *'"enrollEmail":true'*)
      curl -s -c "$S/$p.jar" -b "$S/$p.jar" -o /dev/null -H "X-XSRF-TOKEN: $(xsrf "$p")" -H 'Content-Type: application/json' \
        -d "{\"email\":\"$address\"}" "$api/user/pending/email" ;;
    *)
      curl -s -c "$S/$p.jar" -b "$S/$p.jar" -o /dev/null -H "X-XSRF-TOKEN: $(xsrf "$p")" -X POST "$api/user/pending/code" ;;
  esac
  for _ in $(seq 1 100); do [ "$(codes_mailed "$address" "$log")" -gt "$before" ] && break; sleep 0.1; done
  code=$(grep -aE "mail \(not sent\) to $address, subject \"$CODE_SUBJECT" "$log" | tail -1 | sed -E 's/.* is ([0-9]{3}) ([0-9]{3}).*/\1\2/')
  curl -s -c "$S/$p.jar" -b "$S/$p.jar" -o /dev/null -H "X-XSRF-TOKEN: $(xsrf "$p")" -H 'Content-Type: application/json' \
    -d "{\"code\":\"$code\"}" "$api/user/pending/code/verify"
}

login_through() { # login_through <persona> <login url> <session url> [base]: a redirect sign-in, simulated under skipAuth, on the instance at base (the first one's by default)
  local p=$1 login=$2 session=$3 base=${4:-$B}
  rm -f "$S/$p.jar"
  # The login URL names the person (as=), so the login route sends the browser to the
  # directory, which returns it to the registered callback (the dev proxy's host in .envrc);
  # the walkthrough talks to the server directly, so it follows the callback on the server's
  # own host.
  local location
  location=$(curl -s -D - -o /dev/null -c "$S/$p.jar" -b "$S/$p.jar" "$login" | awk 'tolower($1)=="location:" {print $2}' | tr -d '\r')
  location="$base/${location#*://*/}"
  curl -s -L -c "$S/$p.jar" -b "$S/$p.jar" -o /dev/null "$location"
  curl -s -L -c "$S/$p.jar" -b "$S/$p.jar" -o /dev/null "$session"
}

login_portal() { # login_portal <persona>: the members auth's directory, the address naming the person and the groups the directory gives Client Cleo
  login_through "$1" "$PORTAL/user/directory/login?as=$1&roles=ClientPortal,ClientAccount&returnUrl=/portal/tracker" "$PORTAL/user/session"
}

login_persona() { # login_persona <persona>: the crew auth's persona sign-in, the address naming the person, as the Persona button's page does for the person clicked; the provider attests for its people, so no code follows
  login_through "$1" "$API/user/persona/login?as=$1&returnUrl=/console/dashboard" "$API/user/session"
}

login_google() { # login_google <persona>: the crew auth's Google method, the address naming the person
  login_through "$1" "$API/user/google/login?as=$1&returnUrl=/console/dashboard" "$API/user/session"
}

login_sign_up() { # login_sign_up <persona>: the crew auth's sign-up registration (any Google account, which the governor opens to sign-up before the pioneer comes), the address naming the person
  login_through "$1" "$API/user/sign-up/login?as=$1&returnUrl=/console/dashboard" "$API/user/session"
  # Any Google account is a directory nobody here administers, so nothing attests for her
  # and the sign-in waits for the code like a password's.
  second_factor "$1" "$API" "$1@fleet.example" "$LOG"
}

xsrf() { # xsrf <persona>: the auth's own XSRF cookie, crew-xsrf for the crew, members-xsrf for the client
  local name=crew-xsrf
  [ "$1" = client ] && name=members-xsrf
  awk -v n="$name" '$6==n {print $7}' "$S/$1.jar" | tail -1
}

req() { # req <persona> <method> <url> [body] [extra curl args...]
  local p=$1 m=$2 u=$3 body=${4:-}; shift 4 2>/dev/null || shift $#
  if [ -n "$body" ]; then
    curl -s -L -c "$S/$p.jar" -b "$S/$p.jar" -H "X-XSRF-TOKEN: $(xsrf "$p")" -H 'Content-Type: application/json' \
      -X "$m" -d "$body" -w '\n%{http_code}' "$@" "$u"
  else
    curl -s -L -c "$S/$p.jar" -b "$S/$p.jar" -H "X-XSRF-TOKEN: $(xsrf "$p")" -X "$m" -w '\n%{http_code}' "$@" "$u"
  fi
}

dryrun() { req "$1" "$2" "$3" "$4" -H 'X-Dry-Run: true'; }
warning() { req "$1" POST "$2" "$3" -H 'X-Warning: true'; } # warning <persona> <url> <body>: asks a method that warns what the call would do; nothing is saved

days() { # days <+N|-N>: a mission deadline N days from now, RFC 3339; the seed writes its deadlines relative to seed time, so the walkthrough's keep their distance from them on any calendar day
  date -u -d "$1 days" +%Y-%m-%dT%H:%M:%SZ
}

upload() { # upload <persona> <url> <json> <file>... [-H header]: a multipart @upload, the request part first, a file part per file; a -H after the files adds a header
  local p=$1 u=$2 json=$3; shift 3
  local parts=(); while [ $# -gt 0 ]; do case $1 in -H) parts+=(-H "$2"); shift 2;; *) parts+=(-F "file=@$1"); shift;; esac; done
  curl -s -L -c "$S/$p.jar" -b "$S/$p.jar" -H "X-XSRF-TOKEN: $(xsrf "$p")" -F "request=$json;type=application/json" "${parts[@]}" -w '\n%{http_code}' "$u"
}

droid() { # droid <method> <url> [body]
  local m=$1 u=$2 body=${3:-}
  curl -s -H "Authorization: Bearer $KEY" -H 'Content-Type: application/json' -X "$m" ${body:+-d "$body"} -w '\n%{http_code}' "$u"
}

check() { # check <label> <want-status> <response-with-trailing-status>
  local label=$1 want=$2 resp=$3
  local got=${resp##*$'\n'}
  if [ "$got" = "$want" ]; then
    echo "PASS  $label ($got)"
  else
    echo "FAIL  $label: status $got, want $want: $(echo "$resp" | head -1 | head -c 200)"
    fails=$((fails + 1))
    if [ -n "${LODESTAR_DEBUG:-}" ]; then ls "$S"; for j in "$S"/*.jar; do echo "$j: $(grep -c 'xsrf' "$j") xsrf line(s)"; done; fi
  fi
}

body() { echo "${1%$'\n'*}"; }

py() { python3 -c "import json,sys; rows=json.load(sys.stdin); $1"; }

assert_py() { # assert_py <label> <response> <python expression over rows -> bool>
  local label=$1 resp=$2 expr=$3
  if body "$resp" | py "sys.exit(0 if ($expr) else 1)" 2>/dev/null; then
    echo "PASS  $label"
  else
    echo "FAIL  $label: $(body "$resp" | head -c 200)"; fails=$((fails + 1))
  fi
}

# The seeded sectors' keys: a sector's key is an id nobody types, and the demo world
# fixes the three (schema/devseed), so every URL, body and answer below names a sector by
# its variable. Dawn's and Ember's ids are generated when each is charted: Dawn's is read
# from the sector list once its invitation is accepted, Ember's from the answer of the
# create-your-sector route (DAWN_ID, EMBER_ID).
ANVIL_ID=a1111111-1111-4111-8111-111111111111
BASTION_ID=b2222222-2222-4222-8222-222222222222
CINDER_ID=c3333333-3333-4333-8333-333333333333
ANVIL=$API/sectors/$ANVIL_ID
HAULER=80000000-0000-4000-8000-000000000001
CORVID=80000000-0000-4000-8000-000000000002
CONVOY=80000000-0000-4000-8000-000000000003
COURIER=80000000-0000-4000-8000-000000000004
QUARANTINE=80000000-0000-4000-8000-000000000008
HAMMER=50000000-0000-4000-8000-000000000001
TONGS=50000000-0000-4000-8000-000000000002
KINGFISHER=70000000-0000-4000-8000-000000000001
DOCK_ONE=60000000-0000-4000-8000-000000000001
QUARANTINE_BAY=60000000-0000-4000-8000-000000000002
LANTERN=70000000-0000-4000-8000-000000000003
LANTERN_REFIT=a0000000-0000-4000-8000-000000000001
MULE_REFIT=a0000000-0000-4000-8000-000000000002
SAMARITAN_REFIT=a0000000-0000-4000-8000-000000000003
POD_BOND=b0000000-0000-4000-8000-000000000001
DRONES_BOND=b0000000-0000-4000-8000-000000000002
BULLION_BOND=b0000000-0000-4000-8000-000000000003
HALVARD=10000000-0000-4000-8000-000000000001
MERIDIAN=10000000-0000-4000-8000-000000000002
BASTION_RELAY=10000000-0000-4000-8000-000000000003
CONVOY_SORTIE=90000000-0000-4000-8000-000000000001
BEACON_CALL=d0000000-0000-4000-8000-000000000001

# The cast's accounts. A person is named by the id of their account, never by their
# username, which may change: every role is held under the id, a row that says whose it is
# or who wrote it carries the id (with the username beside it where a page shows who), a
# role method and a view-as session take the id, and a live page's set is keyed by it. The
# bootstrap creates each account of its file under a fixed id (cmd/bootstrap/users.json):
# the crew's accounts, the droid service account among them, are numbered under one
# prefix in the order they joined the cast, and the members' under another. The persona
# sign-in's cast (pkg/auth/crew/cast.json) makes the rest of the crew, each under the id
# its seed chooses from the auth's name and the login (session.SeedUserID: a name-based
# id, UUID version 5, in the library's namespace of seeded users). A person a sign-in
# creates during the run (the navigator, the pioneer) has a generated id, read from the
# list that names them.
account() { # account <persona>: the id of a crew account of the cast: the bootstrap's fixed id, or the id the cast's seed chooses
  python3 - "$1" "$USERS_FILE" "$CAST_FILE" <<'PY'
import json, sys, uuid
login, users, cast = sys.argv[1:4]
crew = json.load(open(users))
for account in crew["users"] + crew["serviceAccounts"]:
    if account["user"] == login:
        print(account["id"])
        sys.exit(0)
if any(persona["login"] == login for persona in json.load(open(cast))["personas"]):
    seeded = uuid.uuid5(uuid.UUID(int=0), "github.com/impulseframework/impulse/session: a seeded user")
    print(uuid.uuid5(seeded, "crew\0" + login))
    sys.exit(0)
sys.exit("walkthrough: " + login + " is not a crew account of the cast")
PY
}
GOVERNOR_ID=$(account governor)
MARSHAL_ID=$(account marshal)
CADET_ID=$(account cadet)
PILOT_ID=$(account pilot)
BOOKING_ID=$(account booking)
ENGINEER_ID=$(account engineer)
ADJUTANT_ID=$(account adjutant)
CLIENT_ID=f1000000-0000-4000-8000-000000000001   # Client Cleo, the first of the members' accounts
UUID="(lambda s: str(__import__('uuid').UUID(s))==s)"   # a python test over a value: it is an id

# Two browser applications share the router tree, so neither is mounted at /: the root
# alone sends a browser to the console's application, and every other unmatched path is
# not found.
r=$(curl -s -o /dev/null -w '%{http_code} %{redirect_url}' "$B/")
if [ "$r" = "307 $B/console/" ]; then echo "PASS  the root alone redirects to the console at /console/ (307)"; else echo "FAIL  the root redirect: $r, want 307 $B/console/"; fails=$((fails + 1)); fi
r=$(curl -s -o /dev/null -w '%{http_code}' "$B/nowhere")
if [ "$r" = 404 ]; then echo "PASS  an unmatched path at the root is not found (404)"; else echo "FAIL  an unmatched path at the root: status $r, want 404"; fails=$((fails + 1)); fi

for p in governor marshal cadet pilot veteran lead dispatcher overseer booking wingco engineer quartermaster supercargo salvor yeoman purser registrar photographer archivist assessor hazards dock watch harbormaster adjutant surveyor armorer liaison; do
  login "$p"
done
login_portal client
login_google navigator
# Every sign-in method starts invite only, and whether one admits a person with no account
# and no invitation is chosen in the running application: the governor opens the sign-up
# registration, and only then does the pioneer, whom the fleet has never seen, get in.
r=$(req governor POST "$API/open-crew-sign-up" '{"name":"sign-up"}'); check "the governor opens the sign-up registration to anyone with a Google account" 204 "$r"
login_sign_up pioneer
echo "--- personas logged in (the crew who keep a password by password and the rest of the crew through the persona sign-in, the navigator through the fleet's directory, the pioneer by signing up with any Google account once the governor has opened that registration, the client through the company directory; every directory simulated) ---"

# ---- what each login page is told ----
# Each outlet's methods route lists the sign-in methods its auth offers, in the order the
# generator program registered them, each at the path the router mounted it: the login
# pages render from the list and name no path of their own.
r=$(curl -s -w '\n%{http_code}' "$API/user/methods"); check "the console tells its login page what the crew auth offers" 200 "$r"
assert_py "four methods: the password form, the fleet's Google directory under the organization's name, the open registration under the provider's, then the persona provider of the test environments, each at its own path, and the pending sign-in's routes" "$r" "[(m['name'],m['kind'],m['path']) for m in rows['methods']]==[('password','password','/console/api/user/password/login'),('google','redirect','/console/api/user/google/login'),('sign-up','redirect','/console/api/user/sign-up/login'),('persona','redirect','/console/api/user/persona/login')] and [m['label'] for m in rows['methods']][1:]==['Lodestar','Google','Persona'] and rows['pending']['confirm']=='/console/api/user/pending/confirm'"
r=$(curl -s -w '\n%{http_code}' "$PORTAL/user/methods"); assert_py "the portal tells its login page the company directory alone" "$r" "[(m['name'],m['method'],m['kind'],m['label']) for m in rows['methods']]==[('directory','google','redirect','Company directory')]"

# ---- the two auths, and the crew's two ways in ----
r=$(req client GET "$PORTAL/user/session"); assert_py "cleo is signed in through the directory" "$r" "rows['authenticated'] and rows['username']=='client'"
r=$(req navigator GET "$API/user/session"); assert_py "the navigator is signed in on the console through the fleet's directory: a crew session like the password personas'" "$r" "rows['authenticated'] and rows['username']=='navigator'"
r=$(req navigator GET "$API/user-domains"); assert_py "the navigator is on no manifest: his first sign-in through the fleet's directory created him seated in the sector whose directory it is, with the default seat its row names, Cinder's SectorCrew, and nowhere else (a directory belongs to one sector)" "$r" "[d['domain'] for d in rows] == ['$CINDER_ID']"
r=$(req governor GET "$API/sectors/$CINDER_ID/crew-sector-user-roles")
assert_py "Cinder's list of the roles held, read by headquarters, carries his SectorCrew, the row's default seat" "$r" "[h['role'] for h in rows if h['username']=='navigator']==['SectorCrew']"
assert_py "and names him by the id of the account his first sign-in created, beside the username a person reads" "$r" "all($UUID(h['userId']) for h in rows) and len({h['userId'] for h in rows if h['username']=='navigator'})==1"
NAVIGATOR_ID=$(body "$r" | py "print([h['userId'] for h in rows if h['username']=='navigator'][0])")
r=$(req client GET "$ANVIL/missions"); check "a client's session is a stranger to the console" 401 "$r"
r=$(req marshal GET "$PORTAL/user-domains"); check "a crew session is a stranger to the portal" 401 "$r"

# ---- the sectors a session reaches, the place switcher's list: user-domains ----
# The list names every sector that seats the person: the sectors the session reaches, and,
# listed as not available, with the reason, a sector that is directory only and whose directory is
# not the one the person signed in through. A sector's sign-in settings restrict its own
# door alone, so a sector that is directory only closes no other.
OPEN="[d['domain'] for d in rows if 'unavailable' not in d]"
UNAVAILABLE="{d['domain']: d['unavailable'] for d in rows if 'unavailable' in d}"
BY_PASSWORD='Bastion admits only people who sign in through its own directory. You signed in with a password.'
THROUGH_THE_FLEET='Bastion admits only people who sign in through its own directory. You signed in through Google Workspace example.'
r=$(req cadet GET "$API/user-domains"); check "cadet's chart lights Anvil only" 200 "$r"
assert_py "cadet's chart is Anvil alone" "$r" "[d['domain'] for d in rows] == ['$ANVIL_ID']"
r=$(req archivist GET "$API/user-domains"); assert_py "archivist's chart lights the sectors that are not directory only: Bastion admits its people through its directory only, and a role held in every sector exempts nobody" "$r" "$OPEN == ['$ANVIL_ID','$CINDER_ID']"
assert_py "and lists Bastion as not available, with the reason: she holds a seat there, and came by password" "$r" "$UNAVAILABLE == {'$BASTION_ID': '$BY_PASSWORD'}"
r=$(req marshal GET "$API/sectors/$CINDER_ID/missions"); check "Cinder is dark for the marshal: the concealed-sector guard answers 404 (opening it by its URL lands the console on the frame's refusal page, in these words)" 404 "$r"

# ---- flight deck: per-persona boards, paged from the descriptor ----
r=$(req cadet GET "$ANVIL/missions?capabilities=Execute&limit=200"); check "cadet lists missions" 200 "$r"
assert_py "cadet sees hazard 1 and 2 only, fourteen of them" "$r" "len(rows)==14 and all(m['hazard'] in (1,2) for m in rows)"
assert_py "cadet's Claim lights on the open low-hazard rows only" "$r" "all(('ClaimMission' in m['zzCapabilities']['Execute']) == (m['statusId']=='open') for m in rows)"
r=$(req marshal GET "$ANVIL/missions"); assert_py "the default page is the descriptor's twenty-five" "$r" "len(rows)==25"
r=$(req pilot GET "$ANVIL/missions?limit=200"); assert_py "pilot: clearance 3 and certifications decide" "$r" "sorted(m['id'][-3:] for m in rows) == ['001','002','004','006','008','012','013','017','019','023','024','027','028','029','032','033']"
r=$(req veteran GET "$ANVIL/missions?limit=200"); assert_py "veteran: NOT (hazard IN (1,2) OR fee < 5000)" "$r" "sorted(m['id'][-3:] for m in rows) == ['002','003','005','007','014','015','016','019','024','025','026','030','031']"
r=$(req wingco GET "$ANVIL/missions?limit=200"); assert_py "wingco: hazard >= 4" "$r" "sorted(m['id'][-3:] for m in rows) == ['003','005','015','016','020','021','025','026','030','031']"
r=$(req wingco GET "$ANVIL/squadrons"); assert_py "wingco: wing IN subject.wings (Forge Wing's two)" "$r" "len(rows)==2"
# The armorer holds no pass that counts in his own name: both hangars reach him through Tongs, a set that follows the squadron set, and the pass's level and expiry decide what he may do there.
r=$(req armorer GET "$ANVIL/hangars"); assert_py "armorer: hangar IN subject.hangarsOpen (the dock Tongs runs and the bay Tongs visits)" "$r" "sorted(h['name'] for h in rows)==['Anvil Dock One','Quarantine Bay']"
r=$(req armorer PATCH "$ANVIL/hangars" "[{\"op\":\"patch\",\"path\":\"/$QUARANTINE_BAY\",\"value\":{\"zone\":\"dock\"}}]"); check "armorer refused the bay: Tongs visits it, Hammer runs it, and his own pass to run it has expired (hangar IN subject.hangarsRun)" 403 "$r"
r=$(req armorer PATCH "$ANVIL/hangars" "[{\"op\":\"patch\",\"path\":\"/$DOCK_ONE\",\"value\":{\"zone\":\"dock\"}}]"); check "armorer writes the dock's zone: Tongs holds it at the run level" 200 "$r"
r=$(req lead GET "$ANVIL/missions?capabilities=Execute,Create&limit=200"); assert_py "lead: Hammer's missions" "$r" "sorted(m['id'][-3:] for m in rows) == ['002','003','005','014','018','020','022','028']"
assert_py "lead: Add sortie lights on the underway convoy only" "$r" "all((m['zzCapabilities']['Create']==['Sorties']) == (m['statusId']=='underway') for m in rows)"
r=$(req archivist GET "$ANVIL/missions?limit=200"); assert_py "archivist: fee redacted until completed" "$r" "rows and all(('fee' in m) == (m['statusId']=='completed') for m in rows)"
r=$(req archivist GET "$ANVIL/missions?sort=fee"); check "the archivist sorts by fee: the masked cells run over the visible projection" 200 "$r"
assert_py "masked fees fall to the NULL region, first ascending in Spanner's placement" "$r" "[('fee' in m) for m in rows] == [False,False,False,False,True,True,True]"
r=$(req archivist GET "$ANVIL/missions?filter=sectorId:eq:$ANVIL_ID,fee:isnull"); assert_py "fee isnull matches exactly the redacted rows" "$r" "len(rows)==4 and all('fee' not in m for m in rows)"
# The list across sectors: Mission declares @listAcrossTenants, so its list is also served
# without the sector's segment. The liaison holds the Cadet's board in Anvil and the
# Archivist's ledger in Cinder, and nothing in Bastion: one request reads both sectors'
# missions, each row under her roles in its own sector and naming it.
r=$(req liaison GET "$API/missions?limit=200&count=true"); check "the liaison lists the missions of every sector she reaches in one request" 200 "$r"
assert_py "every row names its sector: Anvil's low-hazard missions with no fee, Cinder's closed sweep with its fee, nothing of Bastion" "$r" "{m['zzTenant'] for m in rows}=={'$ANVIL_ID','$CINDER_ID'} and all(('fee' in m)==(m['zzTenant']=='$CINDER_ID') for m in rows) and all(m['hazard'] in (1,2) for m in rows if m['zzTenant']=='$ANVIL_ID')"
r=$(req liaison GET "$API/missions?domains=$BASTION_ID"); assert_py "Bastion asked for by name answers no row and no refusal: a sector she does not reach is never named" "$r" "rows==[]"
r=$(req yeoman GET "$API/missions"); check "the yeoman may list missions in no sector: an empty list, not a refusal" 200 "$r"
assert_py "and it is empty" "$r" "rows==[]"
# Who the Missions in every sector page is for: the server tells the global digest whether
# a person may list missions in at least one sector they reach, and the page's menu entry
# and route ask that. A sector's own digest never says it.
r=$(req liaison GET "$API/permission-digest"); assert_py "the global digest tells the liaison's page she lists missions somewhere" "$r" "rows.get('Missions',{}).get('ListAcrossTenants')=='granted'"
r=$(req liaison GET "$API/permission-digest?domain=$ANVIL_ID"); assert_py "Anvil's digest speaks for Anvil: List on missions, and no word of the other sectors" "$r" "'List' in rows.get('Missions',{}) and 'ListAcrossTenants' not in rows.get('Missions',{})"
r=$(req yeoman GET "$API/permission-digest"); assert_py "the yeoman lists the sectors and missions in none of them: her digest names her no list across sectors" "$r" "'List' in rows.get('Sectors',{}) and 'ListAcrossTenants' not in rows.get('Missions',{})"
# The assessor's grid sorts by a hazard it does not display. The key is a named variant
# of INT64 (HazardLevel), concealing, hers only while a mission is open, and left out of
# columns=, so every page turns on the cursor's copy decoded into the field's own type,
# and the missions no longer open walk the NULL region, first in Spanner's placement.
r=$(req assessor GET "$ANVIL/missions?columns=id&limit=200"); every=$(body "$r" | py "print(','.join(sorted(m['id'] for m in rows)))")
page=$(curl -s -D "$S/hazard.h" -L -b "$S/assessor.jar" -H "X-XSRF-TOKEN: $(xsrf assessor)" "$ANVIL/missions?columns=id,title&sort=hazard&limit=2")
seen=$(echo "$page" | py "print(','.join(m['id'] for m in rows))"); shape=$(echo "$page" | py "print(all(sorted(m)==['id','title'] for m in rows))")
next=$(grep -i '^Link:' "$S/hazard.h" | sed -n 's/.*<\([^>]*\)>; rel="next".*/\1/p')
while [ -n "$next" ]; do
  page=$(curl -s -D "$S/hazard.h" -L -b "$S/assessor.jar" -H "X-XSRF-TOKEN: $(xsrf assessor)" "$B$next")
  seen="$seen,$(echo "$page" | py "print(','.join(m['id'] for m in rows))")"
  [ "$(echo "$page" | py "print(all(sorted(m)==['id','title'] for m in rows))")" = True ] || shape=False
  next=$(grep -i '^Link:' "$S/hazard.h" | sed -n 's/.*<\([^>]*\)>; rel="next".*/\1/p')
done
if [ "$(echo "$seen" | tr ',' '\n' | sort | paste -sd,)" = "$every" ] && [ "$shape" = True ]; then echo "PASS  the assessor's hazard sort, a named-variant key outside the projection, pages every Anvil mission once, rows carrying id and title alone"; else echo "FAIL  assessor hazard walk: seen=$seen shape=$shape"; fails=$((fails+1)); fi
r=$(req quartermaster GET "$ANVIL/missions?sort=fee"); check "the quartermaster, granted no fee, is refused the sort naming the field" 403 "$r"
r=$(req marshal GET "$ANVIL/missions?capabilities=Execute&limit=200"); assert_py "marshal: every legal edge lit on the underway convoy" "$r" "{'CompleteMission','FailMission','HoldMission'} <= set(next(m for m in rows if m['id']=='$CONVOY')['zzCapabilities']['Execute'])"
r=$(req marshal GET "$ANVIL/missions?limit=201"); check "a page over Missions' declared maximum of 200 is refused, never clamped" 400 "$r"
r=$(req marshal GET "$ANVIL/missions?limit=all"); check "Missions declares a maximum, so limit=all is refused" 400 "$r"
r=$(req marshal GET "$ANVIL/missions?offset=5"); check "offset is refused; the cursor is its replacement" 400 "$r"
r=$(req marshal GET "$API/pilots?limit=all")
assert_py "the crew roster declares no maximum: limit=all answers every pilot" "$r" "len(rows)==17"
assert_py "a pilot's record is anchored to a person by the id of their account: Pax's row carries his, and his name is the record's own" "$r" "[p['userId'] for p in rows if p['displayName']=='Pilot Pax']==['$PILOT_ID'] and all($UUID(p['userId']) for p in rows)"
# Every paged list request carries an order. The hull catalog and the briefing catalog declare no @order, so a bare GET or a limit on either without a sort is refused naming the two ways out; limit=all reads each whole and unsorted (the hulls in Spanner's own order, the sheets in the catalog's sequence), and a requested sort pages them by cursor.
r=$(req marshal GET "$API/ship-classes"); check "the hull catalog declares no order: a bare GET is refused" 400 "$r"
assert_py "the refusal names the resource and the two ways out" "$r" "rows=={'message':'ShipClasses declares no order; add a sort, or ask limit=all'}"
r=$(req marshal GET "$API/ship-classes?limit=2"); check "a page of the hull catalog without a sort is refused too" 400 "$r"
page=$(curl -s -D "$S/hulls.h" -L -b "$S/marshal.jar" -H "X-XSRF-TOKEN: $(xsrf marshal)" "$API/ship-classes?limit=all")
if [ "$(echo "$page" | py "print(len(rows))")" = 4 ] && ! grep -qi '^Link:' "$S/hulls.h"; then echo "PASS  limit=all reads the whole hull catalog, unsorted, with no Link header"; else echo "FAIL  hull catalog whole read: $(echo "$page" | head -c 200) $(tr '\n' ' ' < "$S/hulls.h" | head -c 300)"; fails=$((fails+1)); fi
page=$(curl -s -D "$S/hulls.h" -L -b "$S/marshal.jar" -H "X-XSRF-TOKEN: $(xsrf marshal)" "$API/ship-classes?sort=designation&limit=2")
grep -qi '^Link:.*rel="next"' "$S/hulls.h" && echo "PASS  a requested sort pages the hull catalog by cursor" || { echo "FAIL  hull catalog sorted: no Link header"; fails=$((fails+1)); }
r=$(req marshal GET "$API/briefing-templates"); check "the briefing catalog declares no order: a bare GET is refused" 400 "$r"
r=$(req marshal GET "$API/briefing-templates?limit=all"); assert_py "read whole, the briefing catalog lists in its own sequence, the standard sheet first, neither by name nor by key" "$r" "[t['id'] for t in rows]==['standard','hazard-first','client-facing','dispatch']"
r=$(req marshal GET "$API/briefing-templates?sort=name"); assert_py "a requested sort orders the briefing catalog by name" "$r" "[t['name'] for t in rows]==sorted(t['name'] for t in rows)"
r=$(req dispatcher GET "$ANVIL/client-rosters/$HALVARD?columns=id,name,contactCount"); check "the client roster, a keyed view, serves a read: the dispatcher reads Halvard Freight's roster row" 200 "$r"
assert_py "the roster row carries the picker's display columns" "$r" "rows['name']=='Halvard Freight' and rows['contactCount']==1"
# The console's pickers read on the maximum each source declares, from the generated descriptor. The roster and the hangars declare one: a picker pages them (the first page with its count and its Link relations, never limit=all) and reads the chosen row by key, and the Ships page's Hangar column reads each ship's hangar by name with the page of ships; the hull catalog declares none, so its picker reads it whole with limit=all. Demonstrates: picker.paged, picker.whole, column.name-field.
page=$(curl -s -D "$S/roster.h" -L -b "$S/dispatcher.jar" -H "X-XSRF-TOKEN: $(xsrf dispatcher)" "$ANVIL/client-rosters?columns=id,name,contactCount&limit=2&count=true")
if [ "$(echo "$page" | py "print(len(rows))")" = 2 ] && grep -qi '^Total-Count: 4' "$S/roster.h" && grep -qi '^Link:.*rel="next"' "$S/roster.h"; then echo "PASS  the roster picker's first page: two of four, the count, and a next relation"; else echo "FAIL  roster picker page: $(echo "$page" | head -c 200) $(tr '\n' ' ' < "$S/roster.h" | head -c 300)"; fails=$((fails+1)); fi
r=$(req dispatcher GET "$ANVIL/client-rosters?columns=id,name&limit=all"); check "the roster is never read whole: limit=all is refused under its maximum" 400 "$r"
r=$(req marshal GET "$ANVIL/hangars?columns=id,name,zone&count=true"); assert_py "the hangar picker's page lists Anvil's two hangars in their declared order" "$r" "[h['name'] for h in rows]==['Anvil Dock One','Quarantine Bay']"
r=$(req marshal GET "$ANVIL/hangars/$DOCK_ONE?columns=id,name"); assert_py "the chosen hangar is read by key, whichever page the picker is on" "$r" "rows['name']=='Anvil Dock One'"
r=$(req marshal GET "$ANVIL/ships?columns=id,hangarId,hangarName&limit=100"); assert_py "the Ships page's Hangar column reads each ship's hangar by name with the page of ships, no second request" "$r" "any(s.get('hangarName') for s in rows) and all(s.get('hangarName') in ('Anvil Dock One','Quarantine Bay') for s in rows if s.get('hangarId'))"
r=$(req marshal GET "$API/ship-classes?columns=id,designation&limit=all"); assert_py "the class picker reads the hull catalog whole, id and designation alone" "$r" "len(rows)==4 and all(set(c)=={'id','designation'} for c in rows)"

# ---- the flight deck's edges, dry runs first ----
r=$(dryrun lead POST "$ANVIL/hold-mission" "{\"missionId\":\"$CONVOY\",\"reason\":\"debris on the lane\"}"); check "lead's dry run of Hold is refused in the notes grant's words: the armed write, before anything is touched" 403 "$r"
r=$(dryrun marshal POST "$ANVIL/hold-mission" "{\"missionId\":\"$CONVOY\",\"reason\":\"debris on the lane\"}"); check "the marshal's dry run of Hold would commit" 200 "$r"
r=$(req lead GET "$ANVIL/missions?limit=200"); assert_py "the dry run left the convoy underway" "$r" "next(m for m in rows if m['id']=='$CONVOY')['statusId']=='underway'"
r=$(req cadet POST "$ANVIL/claim-mission" "{\"missionId\":\"$QUARANTINE\",\"squadronId\":\"$TONGS\"}"); check "cadet claims a hazard-2 mission" 200 "$r"
r=$(req pilot POST "$ANVIL/claim-mission" "{\"missionId\":\"$CONVOY\",\"squadronId\":\"$TONGS\"}"); check "pilot refused the hazard-4 convoy (grant, not body)" 403 "$r"
r=$(req lead POST "$ANVIL/hold-mission" "{\"missionId\":\"$CONVOY\",\"reason\":\"debris on the lane\"}"); check "lead may Execute Hold but holds no Update on the notes: the armed body refuses" 403 "$r"
r=$(req marshal POST "$ANVIL/hold-mission" "{\"missionId\":\"$CONVOY\",\"reason\":\"debris on the lane\"}"); check "the marshal holds the convoy" 200 "$r"
r=$(req quartermaster PATCH "$API/resources" "[{\"op\":\"add\",\"path\":\"/sectors/$ANVIL_ID/sortie-expenses\",\"value\":{\"sortieId\":\"$CONVOY_SORTIE\",\"category\":\"fuel\",\"amount\":100}}]"); check "quartermaster refused while on hold (two hops deep)" 403 "$r"
r=$(req lead POST "$ANVIL/resume-mission" "{\"missionId\":\"$CONVOY\"}"); check "lead resumes the convoy (the loop)" 200 "$r"
r=$(req quartermaster PATCH "$API/resources" "[{\"op\":\"add\",\"path\":\"/sectors/$ANVIL_ID/sortie-expenses\",\"value\":{\"sortieId\":\"$CONVOY_SORTIE\",\"category\":\"fuel\",\"amount\":100}}]"); check "quartermaster books an expense while underway" 200 "$r"
r=$(req booking POST "$ANVIL/stand-down-mission" "{\"missionId\":\"$CONVOY\"}"); check "booking cannot stand down the marshal's booking" 403 "$r"
r=$(req marshal POST "$ANVIL/stand-down-mission" "{\"missionId\":\"$CONVOY\"}"); check "nobody stands down an underway mission (hold it first)" 403 "$r"
r=$(req booking POST "$ANVIL/stand-down-mission" "{\"missionId\":\"$HAULER\"}"); check "booking stands down her own open booking" 200 "$r"
r=$(req marshal GET "$ANVIL/missions/$HAULER"); assert_py "the hauler's row says who booked it by the id of her account, which is what bookedBy = subject compared, and by her username for the page" "$r" "rows['bookedByUserId']=='$BOOKING_ID' and rows['bookedByName']=='booking'"
printf 'Three survey barges through the debris belt; hold formation at the belt edge.' > "$S/brief.txt"
r=$(upload marshal "$ANVIL/attach-mission-document" "{\"missionId\":\"$CONVOY\",\"title\":\"Escort brief\"}" "$S/brief.txt"); check "marshal attaches the escort brief (a multipart @upload the transaction claims)" 200 "$r"
r=$(req marshal GET "$ANVIL/mission-documents?filter=missionId:eq:$CONVOY"); assert_py "the brief is listed, its store key off the wire" "$r" "rows[0]['title']=='Escort brief' and rows[0]['fileName']=='brief.txt' and 'storeKey' not in rows[0]"
assert_py "the row says who attached it by the id of the marshal's account, with her username beside it for the page" "$r" "rows[0]['uploadedByUserId']=='$MARSHAL_ID' and rows[0]['uploadedByName']=='marshal'"
# The BYTES column rides as one base64 string (the generated interface says string, display type bytes), the SHA-256 of the file.
assert_py "the brief's digest is the SHA-256 of its bytes, one base64 string on the wire" "$r" "__import__('base64').b64decode(rows[0]['digest'])==__import__('hashlib').sha256(open('$S/brief.txt','rb').read()).digest()"
DOC=$(body "$r" | py "print(rows[0]['id'])")
# The download is the generated @file route under the read route: Read on MissionDocuments and a Read grant on content open it, the bytes come typed and named by the row, and the key rides as the validator.
r=$(req marshal GET "$ANVIL/mission-documents/$DOC/content" "" -D "$S/doc.hdr"); check "the brief downloads through the generated file route" 200 "$r"
if [ "$(body "$r")" = "$(cat "$S/brief.txt")" ]; then echo "PASS  the download is the brief's bytes"; else echo "FAIL  the download is the brief's bytes: $(body "$r" | head -c 120)"; fails=$((fails + 1)); fi
DOC_ETAG=$(awk 'tolower($1)=="etag:" {print $2}' "$S/doc.hdr" | tr -d '\r')
if grep -qi '^content-type: text/plain' "$S/doc.hdr" && grep -qi '^content-disposition: inline; filename=brief.txt' "$S/doc.hdr" && grep -qi '^cache-control: private, no-cache' "$S/doc.hdr" && [ -n "$DOC_ETAG" ]; then echo "PASS  the file route types and names the download from the row, and sends a validator"; else echo "FAIL  the file route's headers: $(cat "$S/doc.hdr" | tr '\n' ' ' | head -c 300)"; fails=$((fails + 1)); fi
r=$(req marshal GET "$ANVIL/mission-documents/$DOC/content" "" -H "If-None-Match: $DOC_ETAG"); check "a kept copy asks again with the validator and hears 304" 304 "$r"
r=$(req cadet GET "$ANVIL/mission-documents/$DOC/content"); check "the cadet holds no Read on the documents: the file route refuses" 403 "$r"
r=$(req governor GET "$API/sectors/$BASTION_ID/mission-documents/$DOC/content"); check "another sector's document is indistinguishable from none" 404 "$r"
# ---- photographer: the default store beside the Documents store ----
# The two stores' directories (file:// URLs in .envrc): the default store holds the refit photos, the Documents store the mission documents.
FILES_DIR=${APP_FILE_STORE:-file://uploads}; FILES_DIR=${FILES_DIR#file://}
DOCS_DIR=${APP_FILE_STORE_DOCUMENTS:-file://uploads-documents}; DOCS_DIR=${DOCS_DIR#file://}
# AttachRefitPhoto is an @upload with no store: argument (resource.Files, a *string key column on RefitTasks), where the documents went to the Documents store (store: resources.Documents, resource.FilesIn, a resource.Key[Documents] column): one application, two stores, each key column typed for its own.
printf 'PNG hull seals' > "$S/hull.png"
r=$(upload photographer "$ANVIL/attach-refit-photo" "{\"refitId\":\"$SAMARITAN_REFIT\",\"taskNumber\":2}" "$S/hull.png"); check "the photographer attaches a task photo (an @upload on the default store)" 200 "$r"
r=$(req photographer GET "$ANVIL/refit-tasks/$SAMARITAN_REFIT/2/photo" "" -D "$S/photo.hdr"); check "the photo downloads through the task's generated file route" 200 "$r"
PHOTO_ETAG=$(awk 'tolower($1)=="etag:" {print $2}' "$S/photo.hdr" | tr -d '\r')
r=$(req cadet GET "$ANVIL/refit-tasks/$SAMARITAN_REFIT/2/photo"); check "the cadet holds no Read on the tasks: the photo route refuses" 403 "$r"
if [ -d "$FILES_DIR" ] && [ -d "$DOCS_DIR" ]; then if [ -e "$FILES_DIR/$(echo "$PHOTO_ETAG" | tr -d '"')" ] && [ ! -e "$DOCS_DIR/$(echo "$PHOTO_ETAG" | tr -d '"')" ] && [ -e "$DOCS_DIR/$(echo "$DOC_ETAG" | tr -d '"')" ] && [ ! -e "$FILES_DIR/$(echo "$DOC_ETAG" | tr -d '"')" ]; then echo "PASS  two stores: the photo is in the default store's directory and the brief in the documents', neither in the other"; else echo "FAIL  two stores: files $(ls "$FILES_DIR" | tr '\n' ' ') documents $(ls "$DOCS_DIR" | tr '\n' ' ')"; fails=$((fails + 1)); fi; fi
# ---- the orphaned-file cleanup: the job process removes what no row holds ----
# One UUID-named object older than the window is planted in each directory; cmd/jobs cleanup-files reads the live keys through the generated holders and deletes the two orphans, while the brief and the photo, which rows hold, stay.
if [ -d "$FILES_DIR" ] && [ -d "$DOCS_DIR" ]; then
  ORPHAN_DOC=$(python3 -c 'import uuid; print(uuid.uuid4())'); ORPHAN_PHOTO=$(python3 -c 'import uuid; print(uuid.uuid4())')
  printf 'left behind' > "$DOCS_DIR/$ORPHAN_DOC"; touch -d '3 days ago' "$DOCS_DIR/$ORPHAN_DOC"
  printf 'left behind' > "$FILES_DIR/$ORPHAN_PHOTO"; touch -d '3 days ago' "$FILES_DIR/$ORPHAN_PHOTO"
  out=$(go run -tags skipAuth ./cmd/jobs cleanup-files 2>&1)
  if echo "$out" | grep -q "store documents: .* deleted 1 orphaned objects" && echo "$out" | grep -q "the default store: .* deleted 1 orphaned objects"; then echo "PASS  cmd/jobs cleanup-files deletes one orphan per store and reports it"; else echo "FAIL  cmd/jobs cleanup-files: $(echo "$out" | tail -c 600)"; fails=$((fails + 1)); fi
  if [ ! -e "$DOCS_DIR/$ORPHAN_DOC" ] && [ ! -e "$FILES_DIR/$ORPHAN_PHOTO" ] && [ -e "$DOCS_DIR/$(echo "$DOC_ETAG" | tr -d '"')" ] && [ -e "$FILES_DIR/$(echo "$PHOTO_ETAG" | tr -d '"')" ]; then echo "PASS  the orphans are gone and the brief and the photo, which rows hold, remain"; else echo "FAIL  after the cleanup: files $(ls "$FILES_DIR" | tr '\n' ' ') documents $(ls "$DOCS_DIR" | tr '\n' ' ')"; fails=$((fails + 1)); fi
fi
# ---- registrar: the document register; a replaced or deleted file leaves the store with the commit ----
# The release is nobody's code: the patch machinery records the key a transaction lets go of, with the store its column names, and the resource client, on which the Documents store is wired (resource.WithNamedFileStore[resources.Documents]), deletes it from that store once the commit lands. Demonstrates: @file.released, @file.replaced.
r=$(req registrar PATCH "$API/resources" "[{\"op\":\"patch\",\"path\":\"/sectors/$ANVIL_ID/mission-documents/$DOC\",\"value\":{\"title\":\"Escort brief, revised\"}}]"); check "the registrar retitles the brief: an update that leaves the key alone releases nothing" 200 "$r"
r=$(req marshal GET "$ANVIL/mission-documents/$DOC/content" "" -H "If-None-Match: $DOC_ETAG"); check "the retitled brief still answers its validator with 304: the object is untouched" 304 "$r"
printf 'Three survey barges through the debris belt; hold formation at the belt edge. Amended: two barges.' > "$S/brief2.txt"
r=$(upload marshal "$ANVIL/replace-mission-document" "{\"documentId\":\"$DOC\"}" "$S/brief2.txt"); check "the marshal holds no Execute on Replace: refused, nothing stored, nothing released" 403 "$r"
r=$(upload registrar "$ANVIL/replace-mission-document" "{\"documentId\":\"$DOC\"}" "$S/brief2.txt" -H 'X-Dry-Run: true'); check "a dry run of the replacement streams nothing and releases nothing" 200 "$r"
r=$(req marshal GET "$ANVIL/mission-documents/$DOC/content" "" -H "If-None-Match: $DOC_ETAG"); check "after the dry run the original object still answers its validator" 304 "$r"
r=$(upload registrar "$ANVIL/replace-mission-document" "{\"documentId\":\"$DOC\"}" "$S/brief2.txt"); check "the registrar replaces the brief's file: the row points at the new object and the old one is released after the commit" 200 "$r"
r=$(req marshal GET "$ANVIL/mission-documents/$DOC/content" "" -D "$S/doc2.hdr"); check "the download is now the replacement" 200 "$r"
if [ "$(body "$r")" = "$(cat "$S/brief2.txt")" ]; then echo "PASS  the download is the replacement's bytes"; else echo "FAIL  the download is the replacement's bytes: $(body "$r" | head -c 120)"; fails=$((fails + 1)); fi
DOC_ETAG2=$(awk 'tolower($1)=="etag:" {print $2}' "$S/doc2.hdr" | tr -d '\r')
if [ -n "$DOC_ETAG2" ] && [ "$DOC_ETAG2" != "$DOC_ETAG" ]; then echo "PASS  the validator changed with the object"; else echo "FAIL  the validator changed with the object: $DOC_ETAG -> $DOC_ETAG2"; fails=$((fails + 1)); fi
r=$(req marshal GET "$ANVIL/mission-documents/$DOC/content" "" -H "If-None-Match: $DOC_ETAG"); check "a copy kept under the old validator is stale: 200, not 304" 200 "$r"
r=$(req marshal GET "$ANVIL/mission-documents?filter=missionId:eq:$CONVOY"); assert_py "the row carries the replacement's name and digest" "$r" "rows[0]['fileName']=='brief2.txt' and __import__('base64').b64decode(rows[0]['digest'])==__import__('hashlib').sha256(open('$S/brief2.txt','rb').read()).digest()"
if [ -d "$DOCS_DIR" ]; then if [ ! -e "$DOCS_DIR/$(echo "$DOC_ETAG" | tr -d '"')" ] && [ -e "$DOCS_DIR/$(echo "$DOC_ETAG2" | tr -d '"')" ]; then echo "PASS  the Documents store holds the new object and no longer the old one"; else echo "FAIL  the Documents store holds the new object and no longer the old one: $(ls "$DOCS_DIR" | tr '\n' ' ')"; fails=$((fails + 1)); fi; fi
r=$(req cadet PATCH "$API/resources" "[{\"op\":\"remove\",\"path\":\"/sectors/$ANVIL_ID/mission-documents/$DOC\"}]"); check "the cadet holds no Delete on the documents" 403 "$r"
r=$(req registrar PATCH "$API/resources" "[{\"op\":\"remove\",\"path\":\"/sectors/$ANVIL_ID/mission-documents/$DOC\"}]"); check "the registrar deletes the brief: the row goes with the commit and the object with the row" 200 "$r"
r=$(req marshal GET "$ANVIL/mission-documents/$DOC/content"); check "the deleted document's file route answers 404" 404 "$r"
if [ -d "$DOCS_DIR" ]; then if [ ! -e "$DOCS_DIR/$(echo "$DOC_ETAG2" | tr -d '"')" ]; then echo "PASS  no object of the deleted document remains in the Documents store"; else echo "FAIL  no object of the deleted document remains in the Documents store"; fails=$((fails + 1)); fi; fi
r=$(dryrun lead POST "$ANVIL/complete-mission" "{\"missionId\":\"$CONVOY\"}"); check "lead's dry run of Complete would commit (the Paymaster's checker posts the settlement)" 200 "$r"
r=$(req lead POST "$ANVIL/complete-mission" "{\"missionId\":\"$CONVOY\"}"); check "lead completes Hammer's convoy (the method answers with the settlement)" 200 "$r"
assert_py "the settlement is the fee less the booked expenses" "$r" "rows['fee']=='15000' and rows['expenses']=='1600' and rows['net']=='13400'"
r=$(req marshal GET "$ANVIL/missions?limit=200"); assert_py "the convoy completed with its settlement posted through the Paymaster role" "$r" "next(m for m in rows if m['id']=='$CONVOY')['statusId']=='completed' and next(m for m in rows if m['id']=='$CONVOY')['settlement']=='13400'"
r=$(req archivist GET "$ANVIL/missions/$CONVOY/changes"); assert_py "the convoy's history names lead and the RPC that posted the settlement, and no role" "$r" "any(e['source']=='lead, through the RPC CompleteMission' for e in rows['changes']) and all('Paymaster' not in e['source'] for e in rows['changes'])"
assert_py "a change another method made names its own: the marshal's hold of the convoy" "$r" "any(e['source']=='marshal, through the RPC HoldMission' for e in rows['changes'])"

# ---- dispatcher: the two-grant PATCH ----
r=$(req dispatcher PATCH "$API/resources" "[{\"op\":\"patch\",\"path\":\"/sectors/$ANVIL_ID/missions/$QUARANTINE\",\"value\":{\"notes\":\"client called\",\"deadline\":\"$(days +87)\"}}]"); check "dispatcher extends a deadline and notes it" 200 "$r"
r=$(req dispatcher PATCH "$API/resources" "[{\"op\":\"patch\",\"path\":\"/sectors/$ANVIL_ID/missions/$QUARANTINE\",\"value\":{\"deadline\":\"$(days -1)\"}}]"); check "pulling a deadline in is refused (new.deadline >= deadline)" 403 "$r"
r=$(req dispatcher PATCH "$API/resources" "[{\"op\":\"patch\",\"path\":\"/sectors/$ANVIL_ID/missions/$QUARANTINE\",\"value\":{\"assignedSquadronId\":\"50000000-0000-4000-8000-000000000004\"}}]"); check "assigning a foreign squadron is refused (new.x IN subject.set)" 403 "$r"

# ---- booking: fee limit ----
r=$(req booking PATCH "$API/resources" "[{\"op\":\"add\",\"path\":\"/sectors/$ANVIL_ID/missions\",\"value\":{\"clientId\":\"$HALVARD\",\"kindId\":\"courier\",\"title\":\"Walkthrough booking\",\"hazard\":1,\"fee\":26000,\"deadline\":\"$(days +365)\"}}]"); check "booking over the fee limit is refused" 403 "$r"
r=$(req booking PATCH "$API/resources" "[{\"op\":\"add\",\"path\":\"/sectors/$ANVIL_ID/missions\",\"value\":{\"clientId\":\"$HALVARD\",\"kindId\":\"courier\",\"title\":\"Walkthrough booking\",\"hazard\":1,\"fee\":9000,\"deadline\":\"$(days +365)\"}}]"); check "booking within the fee limit" 200 "$r"
BOOKED=$(body "$r" | py "print(rows['missions'][0])")
r=$(req booking GET "$ANVIL/missions/$BOOKED"); check "she reads her own booking, under the fee her grant opens to her: bookedBy = subject holds for the row's author" 200 "$r"
r=$(req marshal GET "$ANVIL/missions/$BOOKED"); assert_py "the server stamped who booked it: the id of her account, and her username beside it for the page" "$r" "rows['bookedByUserId']=='$BOOKING_ID' and rows['bookedByName']=='booking'"

# ---- the briefing: the client-form method ----
r=$(req marshal POST "$ANVIL/compile-briefing" '{"includeHazards":true}'); check "the marshal compiles a briefing (a method that runs outside a transaction)" 200 "$r"
assert_py "the marshal's sheet: every mission, every fee, the hazard board" "$r" "rows['missions']==31 and rows['feesRedacted']==0 and len(rows['hazardBoard'])>0"
r=$(req archivist POST "$ANVIL/compile-briefing" '{"includeHazards":true}'); check "the archivist compiles hers" 200 "$r"
assert_py "the archivist's sheet counts the redactions her grant makes (the hauler stood down above joined the four), the hazard board is withheld" "$r" "rows['missions']==9 and rows['feesRedacted']==5 and rows['hazardWithheld']"
r=$(dryrun marshal POST "$ANVIL/compile-briefing" '{}'); check "a dry run of the client-form method is refused: nothing to roll back" 400 "$r"
r=$(req cadet POST "$ANVIL/compile-briefing" '{}'); check "the cadet holds no briefing" 403 "$r"

# ---- the ledger: the pushdown computed resource ----
r=$(req governor GET "$API/service-ledgers"); assert_py "the ledger lists sectors by fees outstanding, pushed into SQL" "$r" "[l['sectorId'] for l in rows]==['$ANVIL_ID','$BASTION_ID','$CINDER_ID']"
r=$(req governor GET "$API/service-ledgers?filter=name:eq:Bastion"); assert_py "a filter on the ledger is taken into the statement" "$r" "[l['sectorId'] for l in rows]==['$BASTION_ID']"
r=$(req governor GET "$API/service-ledgers?sort=name:desc&limit=1"); assert_py "a page of one, sorted, pushed down" "$r" "[l['sectorId'] for l in rows]==['$CINDER_ID']"

# ---- standing orders: the key-less list ----
# StandingOrders declares no @primarykey, so it is a whole read-only list: a bare GET serves the book in its own order, a sort orders it, limit=all is the explicit spelling of the same shape, and a numeric limit or a cursor is refused naming the key as the way to page. There is no read route and no Read permission to grant.
r=$(req yeoman GET "$API/standing-orders"); check "the yeoman reads the standing orders: a key-less list, served whole on a bare GET" 200 "$r"
assert_py "the whole book in its own order, section by section, neither alphabetical nor keyed" "$r" "[o['section'] for o in rows]==['General','General','Flight','Flight','Hangar','Salvage']"
r=$(req yeoman GET "$API/standing-orders?sort=section"); assert_py "a requested sort orders the book by section" "$r" "[o['section'] for o in rows]==sorted(o['section'] for o in rows) and len(rows)==6"
r=$(req yeoman GET "$API/standing-orders?limit=all"); assert_py "limit=all is the explicit spelling of the one shape" "$r" "len(rows)==6"
r=$(req yeoman GET "$API/standing-orders?limit=10"); check "a key-less list does not page: a limit is refused" 400 "$r"
assert_py "the refusal names the resource, the missing key, and the way to page" "$r" "rows=={'message':'StandingOrders declares no primary key, so its list is served whole and does not page; drop the limit, or declare @primarykey to page'}"
r=$(req yeoman GET "$API/standing-orders?cursor=v4.local.anything"); check "a cursor is refused the same way" 400 "$r"
r=$(req yeoman GET "$API/standing-orders/General"); check "a key-less list has no read route" 404 "$r"
r=$(req cadet GET "$API/standing-orders"); check "the cadet holds no orders desk" 403 "$r"

# ---- the release header ----
# A console build sends the release it was built from in X-Api-Version, and a server built
# from a release refuses a release outside what its console outlet answers (oldest answered
# 0.1.0, cmd/generate) with 412 naming its own. This stack runs APP_VERSION=dev on the
# server, and a server whose version is not a release checks nothing, so a request here with
# -H 'X-Api-Version: 0.0.1' is answered rather than refused: there is no walkthrough check for
# the 412. test/integration/apiversion_test.go proves it over a served router built from
# release 1.4.0.

# ---- expense manifests: the rendered file ----
# ExpenseManifests is a keyed @computed struct with a struct-scope @file: the purser's Read grant on content opens GET .../{missionId}/content, whose bytes ExpenseManifestContent renders as a text/csv sheet at request time, its digest the validator.
r=$(req purser GET "$ANVIL/expense-manifests?limit=200"); check "the purser lists the sector's expense manifests" 200 "$r"
assert_py "the convoy's manifest counts its sorties and sums its booked expenses" "$r" "next(m for m in rows if m['missionId']=='$CONVOY')['sorties']==1 and next(m for m in rows if m['missionId']=='$CONVOY')['expenses']=='1600'"
r=$(req purser GET "$ANVIL/expense-manifests/$CONVOY/content" "" -D "$S/manifest.hdr"); check "the purser downloads the convoy's manifest, a CSV sheet rendered on request" 200 "$r"
if grep -qi '^content-type: text/csv' "$S/manifest.hdr" && [ "$(body "$r" | head -1)" = "sortie,pilot,launchedAt,category,amount,memo" ] && [ "$(body "$r" | grep -c .)" -eq 4 ]; then echo "PASS  the sheet is text/csv, a header and one line per booked expense (the convoy's three, the quartermaster's among them)"; else echo "FAIL  the sheet: $(body "$r" | head -c 200)"; fails=$((fails + 1)); fi
if [ "$(body "$r" | tail -n +2 | grep . | cut -d, -f2 | sort -u)" = "Flight Lead Lior" ]; then echo "PASS  each line names the sortie's pilot as the pilots' roster does, never by the account id the sortie holds"; else echo "FAIL  the sheet's pilot column: $(body "$r" | tail -n +2 | grep . | cut -d, -f2 | sort -u | tr '\n' ' ' | head -c 200)"; fails=$((fails + 1)); fi
MANIFEST_ETAG=$(awk 'tolower($1)=="etag:" {print $2}' "$S/manifest.hdr" | tr -d '\r')
r=$(req purser GET "$ANVIL/expense-manifests/$CONVOY/content" "" -H "If-None-Match: $MANIFEST_ETAG"); check "the sheet's digest is its validator: a kept copy hears 304" 304 "$r"
r=$(req marshal GET "$ANVIL/expense-manifests/$CONVOY/content"); check "the marshal holds no Read on the manifests: the file route refuses" 403 "$r"
r=$(req purser GET "$ANVIL/expense-manifests/80000000-0000-4000-8000-0000000000ff/content"); check "a manifest of a mission that is not the sector's is 404" 404 "$r"

# ---- hangar deck ----
r=$(req engineer PATCH "$API/resources" "[{\"op\":\"patch\",\"path\":\"/sectors/$ANVIL_ID/refits/$LANTERN_REFIT\",\"value\":{\"estimate\":1000}}]"); check "engineer's estimate refused before inspection" 403 "$r"
r=$(req engineer POST "$ANVIL/inspect-ship" "{\"refitId\":\"$LANTERN_REFIT\"}"); check "engineer inspects the Lantern (the method answers a typed report)" 200 "$r"
assert_py "the inspection report names the ship" "$r" "rows['shipName']=='Lantern'"
r=$(req engineer PATCH "$API/resources" "[{\"op\":\"patch\",\"path\":\"/sectors/$ANVIL_ID/refits/$LANTERN_REFIT\",\"value\":{\"estimate\":1000.6}}]"); check "estimate lands after inspection (rounded)" 200 "$r"
r=$(req engineer GET "$ANVIL/refits/$LANTERN_REFIT"); assert_py "the refit says who opened it by the id of the engineer's account, with his username beside it for the page" "$r" "rows['openedByUserId']=='$ENGINEER_ID' and rows['openedByName']=='engineer'"
r=$(req engineer POST "$ANVIL/begin-refit" "{\"refitId\":\"$LANTERN_REFIT\"}"); check "begin refit" 200 "$r"
r=$(req engineer POST "$ANVIL/start-flight-test" "{\"refitId\":\"$LANTERN_REFIT\"}"); check "start flight test (marked-file method)" 200 "$r"
r=$(req engineer POST "$ANVIL/fail-flight-test" "{\"refitId\":\"$LANTERN_REFIT\"}"); check "fail flight test (the backward edge)" 200 "$r"
r=$(req engineer POST "$ANVIL/start-flight-test" "{\"refitId\":\"$LANTERN_REFIT\"}"); check "start flight test again" 200 "$r"
r=$(req engineer POST "$ANVIL/pass-flight-test" "{\"refitId\":\"$LANTERN_REFIT\"}"); check "pass flight test stamps LastRefitAt" 200 "$r"
r=$(req engineer POST "$ANVIL/scrap-ship" "{\"refitId\":\"$MULE_REFIT\"}"); check "engineer holds no Scrap" 403 "$r"
r=$(req marshal POST "$ANVIL/scrap-ship" "{\"refitId\":\"$MULE_REFIT\"}"); check "marshal scraps from inspected" 200 "$r"
r=$(req marshal POST "$ANVIL/scrap-ship" "{\"refitId\":\"$SAMARITAN_REFIT\"}"); check "marshal scraps from in_refit (three chutes into one pit)" 200 "$r"
r=$(req pilot POST "$ANVIL/hail-ship" "{\"shipId\":\"$KINGFISHER\"}"); check "pilot hails a docked ship (the Touch answers No Content)" 204 "$r"
r=$(req pilot POST "$ANVIL/hail-ship" "{\"shipId\":\"$LANTERN\"}"); check "pilot cannot hail the quarantined Lantern" 403 "$r"
# The ARRAY<INT64> column rides as a JSON array of numbers (the generated interface says number[]); a ship with no bays carries [].
r=$(req marshal GET "$ANVIL/ships?limit=100"); assert_py "the Stubborn Mule's cargo bays are a JSON array of numbers and the Kingfisher's an empty array" "$r" "next(s for s in rows if s['registry']=='LS-202')['cargoBays']==[60,60,30] and next(s for s in rows if s['registry']=='LS-101')['cargoBays']==[]"
r=$(req marshal GET "$ANVIL/ships?sort=cargoBays:asc"); check "a sort naming the array column answers 400" 400 "$r"
# A nullable ARRAY<STRING(16)> column typed by the plain slice: NULL (Tongs has not filed) and [] (a stated none) are different answers, and a null in a PATCH is accepted where the column allows it and refused where it does not.
r=$(req marshal GET "$ANVIL/squadrons"); assert_py "Hammer's callsigns are filed and Tongs's are null (not yet filed)" "$r" "next(s for s in rows if s['name']=='Hammer')['callsigns']==['Hammerfall','Anvil Actual'] and next(s for s in rows if s['name']=='Tongs')['callsigns'] is None"
r=$(req marshal PATCH "$API/resources" "[{\"op\":\"patch\",\"path\":\"/sectors/$ANVIL_ID/squadrons/$TONGS\",\"value\":{\"callsigns\":[]}}]"); check "marshal files Tongs as flying silent ([] is a stated answer)" 200 "$r"
r=$(req marshal PATCH "$API/resources" "[{\"op\":\"patch\",\"path\":\"/sectors/$ANVIL_ID/squadrons/$TONGS\",\"value\":{\"callsigns\":null}}]"); check "a null clears the filing (the column allows NULL, the request struct says so)" 200 "$r"
r=$(req marshal GET "$ANVIL/squadrons/$TONGS"); assert_py "Tongs reads back null after the clear" "$r" "rows['callsigns'] is None"
r=$(req marshal PATCH "$API/resources" "[{\"op\":\"patch\",\"path\":\"/sectors/$ANVIL_ID/ships/$KINGFISHER\",\"value\":{\"cargoBays\":null}}]"); check "a null into the NOT NULL array column is refused at decode" 400 "$r"
r=$(req dock GET "$ANVIL/refits"); d=${r##*$'\n'}
r=$(req watch GET "$ANVIL/refits"); n=${r##*$'\n'}
if { [ "$d" = 200 ] && [ "$n" = 403 ]; } || { [ "$d" = 403 ] && [ "$n" = 200 ]; }; then echo "PASS  exactly one shift sees the hangar deck (dara=$d nadia=$n)"; else echo "FAIL  shift pair: dara=$d nadia=$n"; fails=$((fails+1)); fi

# ---- live pages: the fleet board that stays current ----
# The harbormaster's fleet board at Anvil and one ship open are two live requests: each carries the
# tab's id in X-Subscribe and the version it last saw in _v, the server registers the subscription
# before it runs the query and answers with a private Cache-Control, and the record is readable in
# the emulator's REST API as the owner. The engineer's refit of the Patient Heron (in_refit ->
# flight_test -> cleared) stamps the ship, so the commit publishes exactly two change documents into
# Hollis's set, the row and the list, and both pages ask again by the document's timestamp. The
# hazard analyst watching Cinder's fleet receives nothing, and the cadet, with no List on Ships, is refused
# as before and never subscribed. Skipped when the stack runs without the Firestore emulator.
# Demonstrates: live.pages.
FS=${FIRESTORE_EMULATOR_HOST:-}
FS_PROJECT=   # the project the live driver opened the emulator under: read off the token route below, the way the browser gets it
FS_DB=${APP_FIRESTORE_DATABASE:-(default)}
HERON=70000000-0000-4000-8000-000000000009
HERON_REFIT=a0000000-0000-4000-8000-000000000008
TAB=walkthrough-$(date +%s)   # the tab id a browser mints: 1 to 64 of [A-Za-z0-9_-]
SEED=seed-$(date +%s%N)       # the version a page asks by before any change arrived
uid() { # uid <persona>: a console persona's live principal id, the crew auth's name and the id of the persona's account joined by | (live.PrincipalID): the uid of the persona's change set and browser identity, which a change of username leaves as it is
  echo "crew|$(account "$1")"
}
uid_path() { # uid_path <persona>: the persona's uid as a URL path segment, its | written %7C
  echo "crew%7C$(account "$1")"
}
fsdocs() { # fsdocs <collection path>: the emulator's documents under the path, read as the owner (an empty collection answers {})
  curl -s -H 'Authorization: Bearer owner' "http://$FS/v1/projects/$FS_PROJECT/databases/$FS_DB/documents/$1"
}
assert_fs() { # assert_fs <label> <collection path> <python expression over rows -> bool>: rows are the documents' fields flattened, with _at the server timestamp
  local label=$1 path=$2 expr=$3
  if fsdocs "$path" | python3 -c "import json,sys; docs=json.load(sys.stdin).get('documents',[]); rows=[{k:list(v.values())[0] for k,v in d.get('fields',{}).items()}|{'_at':d.get('fields',{}).get('at',{}).get('timestampValue','')} for d in docs]; sys.exit(0 if ($expr) else 1)" 2>/dev/null; then
    echo "PASS  $label"
  else
    echo "FAIL  $label: $(fsdocs "$path" | head -c 300)"; fails=$((fails + 1))
  fi
}
change_at() { # change_at <persona> <kind>: the server timestamp of the persona's change document of that kind, as unix microseconds, the _v the browser asks again by
  fsdocs "users/$(uid_path "$1")/changes" | python3 -c "
import json,sys,datetime
docs=json.load(sys.stdin).get('documents',[])
at=[d['fields']['at']['timestampValue'] for d in docs if d['fields']['kind']['stringValue']=='$2'][0]
whole,_,frac=at[:-1].partition('.')
t=datetime.datetime.strptime(whole,'%Y-%m-%dT%H:%M:%S').replace(tzinfo=datetime.timezone.utc)
print(int(t.timestamp())*1000000+int((frac+'000000')[:6]))"
}
cache_header() { # cache_header <label> <headers file> <want>: the response's Cache-Control is exactly <want>
  local got; got=$(awk 'tolower($1)=="cache-control:" {sub(/^[^:]*: */,""); print}' "$2" | tr -d '\r' | tail -1)
  if [ "$got" = "$3" ]; then echo "PASS  $1 (Cache-Control: $got)"; else echo "FAIL  $1: Cache-Control is '$got', want '$3'"; fails=$((fails + 1)); fi
}
if [ -z "$FS" ]; then echo "SKIP  live pages: FIRESTORE_EMULATOR_HOST is unset, the stack serves none"; else
login harbormaster
r=$(req harbormaster GET "$API/live/token"); check "the token route hands Hollis her identity on the emulator" 200 "$r"
assert_py "the payload names her uid, the emulator host and the project the driver opened, with no custom token" "$r" "rows['uid']=='$(uid harbormaster)' and rows['emulator']=='$FS' and rows['token']=='' and rows['project']!='' and rows['project']==('${GOOGLE_CLOUD_FIRESTORE_PROJECT:-}' or rows['project'])"
FS_PROJECT=$(body "$r" | py "print(rows['project'])")
r=$(req harbormaster GET "$ANVIL/ships?_v=$SEED" "" -H "X-Subscribe: $TAB" -D "$S/live-list.h"); check "the fleet board at Anvil, live: X-Subscribe and _v" 200 "$r"
cache_header "the live list is the browser's to cache for five minutes" "$S/live-list.h" "private, max-age=300"
r=$(req harbormaster GET "$ANVIL/ships/$HERON?_v=$SEED" "" -H "X-Subscribe: $TAB" -D "$S/live-row.h"); check "the Patient Heron open on her board, live" 200 "$r"
HERON_BEFORE=$(body "$r" | py "print(rows['lastRefitAt'])")   # the seeded stamp, which the pass replaces
cache_header "the live read is cacheable the same way" "$S/live-row.h" "private, max-age=300"
r=$(req harbormaster GET "$ANVIL/ships" "" -D "$S/plain-list.h"); check "the same list asked plainly" 200 "$r"
cache_header "a request without _v stays uncached" "$S/plain-list.h" "no-cache, no-store, must-revalidate"
# A subscription's record names the sectors it is held over (domains): the one sector of a sector's list, the empty one alone for a row and for the list of a resource that belongs to no sector. A request is also put on record for the list of each resource its names are read from: a ship shows its hangar's name and its class's, so both requests register Anvil's hangars and the ship classes.
assert_fs "four subscriptions are on record for her tab: the Heron's row, the Anvil list, and the two lists their names are read from, Anvil's hangars and the ship classes" subscriptions "sorted((d['resource'],d['key'],[x['stringValue'] for x in d['domains']['values']]) for d in rows if d['principal']=='$(uid harbormaster)' and d['tab']=='$TAB')==[('Hangars','',['$ANVIL_ID']),('ShipClasses','',['']),('Ships','',['$ANVIL_ID']),('Ships','$HERON',[''])]"
r=$(req hazards GET "$API/sectors/$CINDER_ID/ships?_v=$SEED" "" -H "X-Subscribe: $TAB-hazards"); check "the hazard analyst's fleet board at Cinder, live" 200 "$r"
assert_fs "the hazard analyst's Cinder list is on record" subscriptions "any(d['principal']=='$(uid hazards)' and d['tab']=='$TAB-hazards' and d['resource']=='Ships' and [x['stringValue'] for x in d['domains']['values']]==['$CINDER_ID'] for d in rows)"
r=$(req cadet GET "$ANVIL/ships"); check "the cadet holds no List on Ships" 403 "$r"
r=$(req cadet GET "$ANVIL/ships?_v=$SEED" "" -H "X-Subscribe: $TAB-cadet"); check "asking live changes nothing for her: refused as before" 403 "$r"
assert_fs "no record was written for the refused request" subscriptions "not any(d['principal']=='$(uid cadet)' for d in rows)"
r=$(req engineer POST "$ANVIL/start-flight-test" "{\"refitId\":\"$HERON_REFIT\"}"); check "the engineer starts the Heron's flight test" 200 "$r"
r=$(req engineer POST "$ANVIL/pass-flight-test" "{\"refitId\":\"$HERON_REFIT\"}"); check "the Heron passes: the commit stamps the ship and publishes" 200 "$r"
assert_fs "Hollis's set holds exactly two documents, the row and the list, each with its server timestamp" "users/$(uid_path harbormaster)/changes" "sorted((d['kind'],d['resource'],d.get('key',''),d.get('domain',''),d.get('deleted',False)) for d in rows)==[('list','Ships','','$ANVIL_ID',False),('row','Ships','$HERON','',False)] and all(d['_at'] for d in rows)"
LIST_V=$(change_at harbormaster list); ROW_V=$(change_at harbormaster row)
r=$(req harbormaster GET "$ANVIL/ships?_v=$LIST_V" "" -H "X-Subscribe: $TAB" -D "$S/refetch-list.h"); check "the fleet board asks again by the list document's timestamp (_v=$LIST_V)" 200 "$r"
cache_header "the refetched list is cacheable under its new version" "$S/refetch-list.h" "private, max-age=300"
r=$(req harbormaster GET "$ANVIL/ships/$HERON?_v=$ROW_V" "" -H "X-Subscribe: $TAB"); check "the ship's page asks again by the row document's timestamp (_v=$ROW_V)" 200 "$r"
assert_py "the refetched Heron carries a new LastRefitAt, the pass's commit timestamp" "$r" "rows['lastRefitAt'] is not None and rows['lastRefitAt'] != '$HERON_BEFORE'"
assert_fs "the hazard analyst watching Cinder's fleet received nothing" "users/$(uid_path hazards)/changes" "len(rows)==0"
assert_fs "the cadet, never subscribed, received nothing" "users/$(uid_path cadet)/changes" "len(rows)==0"
r=$(req harbormaster POST "$API/live/renew" "{\"tab\":\"$TAB\",\"subscriptions\":[{\"resource\":\"Ships\",\"domain\":\"$ANVIL_ID\"},{\"resource\":\"Ships\",\"key\":\"$HERON\",\"domain\":\"$ANVIL_ID\"},{\"resource\":\"Refits\",\"domain\":\"$ANVIL_ID\"}]}" -H "X-Subscribe: $TAB"); check "the tab renews its subscriptions" 200 "$r"
assert_py "the two Ships subscriptions are kept and the Refits one, which her grants do not cover, is dropped" "$r" "[s['resource'] for s in rows['kept']]==['Ships','Ships'] and [s['resource'] for s in rows['dropped']]==['Refits'] and rows['expiresAt']"
r=$(req harbormaster POST "$API/live/unsubscribe" "{\"tab\":\"$TAB\",\"all\":false}" -H "X-Subscribe: $TAB"); check "the tab leaves" 204 "$r"
assert_fs "the tab's subscriptions are gone" subscriptions "not any(d['principal']=='$(uid harbormaster)' and d['tab']=='$TAB' for d in rows)"
r=$(req hazards POST "$API/live/unsubscribe" "{\"tab\":\"$TAB-hazards\",\"all\":true}"); check "the hazard analyst logs out of live pages: everything of the principal's" 204 "$r"
assert_fs "no subscription of the hazard analyst's remains" subscriptions "not any(d['principal']=='$(uid hazards)' for d in rows)"
fi

# ---- feature flags: the commendations desk ----
# The commendations desk (Commendations, and the commendations count on every crew member's
# card) is behind the one feature flag Lodestar declares, and the flag is seeded off. Off, the
# desk's routes answer the router's own 404, its arm of the consolidated patch answers as an
# unknown resource, the digest leaves the desk and the card's field out, and the field named in
# a request is unknown. The adjutant, who holds FeatureAdministrator, reads the flags as the
# Feature flags page does (name, description, state, and who last turned the flag on or off
# and when: nobody, for a flag only the deploy step has written), turns the flag on through
# SetFeature, and the desk answers, the digest carries it, Pax's card counts his citations,
# and the flag's history, which the page opens in a pop-up, lists the flip by her name. A second server process on another port against the same emulators, built from
# this tree and started before the flip, serves the desk at its next request with no restart:
# the flip is signaled on the features kind of the live service's signals document. Off again,
# both refuse. The second process is skipped when the stack runs without the Firestore emulator
# (the five-minute backstop alone would carry the flip then). Demonstrates: @feature, @feature.field, feature.history.
SECOND_PORT=${LODESTAR_SECOND_PORT:-8091}
B2=http://127.0.0.1:$SECOND_PORT
API2=$B2/console/api
PAX=30000000-0000-4000-8000-000000000004
RECENT="(lambda s: 0 <= (__import__('datetime').datetime.now(__import__('datetime').timezone.utc) - __import__('datetime').datetime.strptime(s.split('.')[0].rstrip('Z'), '%Y-%m-%dT%H:%M:%S').replace(tzinfo=__import__('datetime').timezone.utc)).total_seconds() <= 86400)"
if [ -n "$FS" ]; then
  # The second instance: the same binary from this tree, the stack's own environment, another port.
  ( cd "$(dirname "$0")" && go build -tags skipAuth -o "$S/lodestar-second" . && exec env PORT="$SECOND_PORT" "$S/lodestar-second" ) >"$S/second.log" 2>&1 &
  SECOND_PID=$!
fi
login_second() { # login_second <persona>: the persona signed in on the second instance the way they sign in, its jar kept apart (the instances share no cookie key)
  local p=$1
  if ! keeps_password "$p"; then
    login_through "$p.2" "$API2/user/persona/login?as=$p&returnUrl=/console/dashboard" "$API2/user/session" "$B2"
    return
  fi
  rm -f "$S/$p.2.jar"
  curl -s -L -c "$S/$p.2.jar" -b "$S/$p.2.jar" -o /dev/null "$API2/user/session"
  curl -s -c "$S/$p.2.jar" -b "$S/$p.2.jar" -o /dev/null -H "X-XSRF-TOKEN: $(awk '$6=="crew-xsrf" {print $7}' "$S/$p.2.jar" | tail -1)" -H 'Content-Type: application/json' \
    -d "{\"username\":\"$p\",\"password\":\"follow-the-lodestar-home\"}" "$API2/user/password/login"
  # The second instance mails the code itself, so it is read from that instance's log.
  second_factor "$p.2" "$API2" "$p@fleet.example" "$S/second.log"
}
login adjutant
r=$(req adjutant GET "$API/features"); check "the features route answers anyone signed in: nothing is on" 200 "$r"
assert_py "the enabled set is empty" "$r" "rows=={'enabled':[]}"
r=$(req cadet GET "$API/features"); assert_py "the cadet reads the same set with no grant on the flags" "$r" "rows=={'enabled':[]}"
r=$(req adjutant GET "$API/feature-flags"); check "the adjutant lists the flags (List on FeatureFlags): the Feature flags page's rows" 200 "$r"
assert_py "one flag, commendations, off, with its description, flipped by nobody and never: the deploy step that declared it is no flip" "$r" "len(rows)==1 and rows[0]['name']=='commendations' and rows[0]['enabled'] is False and rows[0]['description'].startswith('Commendations lets headquarters cite a pilot') and rows[0]['updatedBy']=='' and rows[0]['updatedAt'] is None"
r=$(req adjutant GET "$API/feature-flags?sort=updatedAt"); check "a sort on when a flag was last flipped is refused: the list works it out of the history and is not ordered by it" 400 "$r"
r=$(req adjutant GET "$API/feature-flags/commendations/changes"); check "the flag's history, under the grant that lists the flags" 200 "$r"
assert_py "nobody has flipped it: an empty list" "$r" "rows=={'changes':[],'more':False}"
r=$(req adjutant GET "$API/commendations"); check "the desk is dark while the flag is off: the router's own 404" 404 "$r"
r=$(req adjutant GET "$API/commendations/e0000000-0000-4000-8000-000000000001"); check "a seeded citation's read is not found either" 404 "$r"
r=$(req adjutant PATCH "$API/resources" "[{\"op\":\"add\",\"path\":\"/commendations\",\"value\":{\"pilotId\":\"$PAX\",\"citation\":\"Filed while the desk is dark\"}}]"); check "the desk's arm of the consolidated patch answers as an unknown resource" 400 "$r"
r=$(req adjutant GET "$API/permission-digest"); assert_py "the adjutant's digest leaves the desk and the card's field out and carries the flags and the flip" "$r" "'Commendations' not in rows and 'PilotCards.commendations' not in rows and rows['FeatureFlags']['List']=='granted' and rows['SetFeature']['Execute']=='granted'"
r=$(req pilot GET "$API/pilot-cards?columns=userId,commendations"); check "a gated field named in a request is an unknown field while the flag is off" 400 "$r"
r=$(req pilot GET "$API/pilot-cards")
assert_py "Pax's card carries no commendations field" "$r" "len(rows)==1 and 'commendations' not in rows[0]"
assert_py "the one card is his own, keyed by the id of his account, and named by the pilot's record" "$r" "rows[0]['userId']=='$PILOT_ID' and rows[0]['displayName']=='Pilot Pax'"
r=$(req cadet POST "$API/set-feature" '{"name":"commendations","enabled":true}'); check "the cadet holds no Execute on SetFeature" 403 "$r"
r=$(req cadet GET "$API/feature-flags"); check "nor List on the flags" 403 "$r"
r=$(req cadet GET "$API/feature-flags/commendations/changes"); check "so a flag's history is refused too" 403 "$r"
r=$(req adjutant GET "$API/feature-flags/nonesuch/changes"); check "the history of a flag the package does not declare is not found" 404 "$r"
r=$(req adjutant POST "$API/set-feature" '{"name":"nonesuch","enabled":true}'); check "a flag the package does not declare is not found" 404 "$r"
r=$(dryrun adjutant POST "$API/set-feature" '{"name":"commendations","enabled":true}'); check "a dry run of the flip runs the frame and rolls back" 200 "$r"
r=$(req adjutant GET "$API/features"); assert_py "the dry run changed nothing" "$r" "rows=={'enabled':[]}"
if [ -n "$SECOND_PID" ]; then
  for i in $(seq 1 600); do (echo > /dev/tcp/127.0.0.1/"$SECOND_PORT") >/dev/null 2>&1 && break || sleep 0.5; done
  if (echo > /dev/tcp/127.0.0.1/"$SECOND_PORT") >/dev/null 2>&1; then echo "PASS  a second server process is up on :$SECOND_PORT against the same emulators"; else echo "FAIL  the second server process did not come up: $(tail -5 "$S/second.log" | tr '\n' ' ' | head -c 300)"; fails=$((fails+1)); fi
  login_second adjutant
  r=$(req adjutant.2 GET "$API2/features"); assert_py "the second instance loaded the flag off at start" "$r" "rows=={'enabled':[]}"
  r=$(req adjutant.2 GET "$API2/commendations"); check "the desk is dark on the second instance too" 404 "$r"
fi
r=$(req adjutant POST "$API/set-feature" '{"name":"commendations","enabled":true}'); check "the adjutant turns the commendations desk on" 200 "$r"
assert_py "the answer is the flag as written, stamped now" "$r" "rows['name']=='commendations' and rows['enabled'] is True and $RECENT(rows['updatedAt'])"
r=$(req adjutant GET "$API/features"); assert_py "the features route lists it" "$r" "rows=={'enabled':['commendations']}"
r=$(req adjutant GET "$API/feature-flags/commendations"); check "the flag read by name (Read on FeatureFlags)" 200 "$r"
assert_py "on, last flipped by the adjutant, by the name she signs in under, within the last day: what the page lists" "$r" "rows['enabled'] is True and rows['updatedBy']=='adjutant' and $RECENT(rows['updatedAt'])"
r=$(req adjutant GET "$API/feature-flags/commendations/changes"); assert_py "the flag's history holds the one flip: turned on, by the adjutant, within the last day" "$r" "rows['more'] is False and [(c['enabled'],c['changedBy']) for c in rows['changes']]==[(True,'adjutant')] and $RECENT(rows['changes'][0]['changedAt'])"
r=$(req adjutant GET "$API/commendations"); check "the desk answers at once on the instance that flipped" 200 "$r"
assert_py "the seeded citations, newest first" "$r" "[c['citation'] for c in rows]==['Talked a drifting hauler crew through a cold restart','Brought the Kingfisher home on one engine','Held formation through the debris belt with a cracked canopy']"
r=$(req adjutant GET "$API/commendations?filter=pilotId:eq:$PAX"); assert_py "Pax's two, off the index" "$r" "len(rows)==2 and all(c['pilotId']=='$PAX' for c in rows)"
r=$(req adjutant GET "$API/permission-digest"); assert_py "the digest now carries the desk and the card's field" "$r" "rows['Commendations']['List']=='granted' and rows['Commendations']['Create']=='granted' and 'PilotCards.commendations' in rows"
r=$(req pilot GET "$API/pilot-cards?columns=userId,commendations"); check "the card's field is served under the crew's grant" 200 "$r"
assert_py "Pax's card counts his two citations" "$r" "rows[0]['commendations']==2"
r=$(req adjutant PATCH "$API/resources" "[{\"op\":\"add\",\"path\":\"/commendations\",\"value\":{\"pilotId\":\"$PAX\",\"citation\":\"Flew the Hesper's wounded home through the belt\"}}]"); check "the adjutant files a citation on Pax's record" 200 "$r"
r=$(req adjutant GET "$API/commendations?filter=pilotId:eq:$PAX"); assert_py "the desk says who filed each citation by the id of their account, with the username beside it for the page: hers on the one just filed, the governor's and the marshal's on the seeded two" "$r" "sorted((c['awardedByUserId'],c['awardedByName']) for c in rows)==sorted([('$ADJUTANT_ID','adjutant'),('$GOVERNOR_ID','governor'),('$MARSHAL_ID','marshal')]) and [c['awardedByName'] for c in rows if c['citation'].startswith('Flew the Hesper')]==['adjutant']"
r=$(req pilot GET "$API/pilot-cards?columns=userId,commendations"); assert_py "the card counts three" "$r" "rows[0]['commendations']==3"
r=$(req cadet GET "$API/commendations"); check "the cadet holds no desk: the flag opens the route, the grant still decides" 403 "$r"
if [ -n "$SECOND_PID" ]; then
  tries=0; for i in $(seq 1 40); do tries=$i; r=$(req adjutant.2 GET "$API2/commendations"); [ "${r##*$'\n'}" = 200 ] && break; sleep 0.25; done
  check "the second instance serves the desk at its next request, no restart (the features kind's signal; answered on try $tries)" 200 "$r"
  assert_py "with the four citations" "$r" "len(rows)==4"
  r=$(req adjutant.2 GET "$API2/features"); assert_py "its features route lists the flag" "$r" "rows=={'enabled':['commendations']}"
fi
r=$(req adjutant POST "$API/set-feature" '{"name":"commendations","enabled":false}'); check "the adjutant turns the desk off again" 200 "$r"
r=$(req adjutant GET "$API/feature-flags/commendations/changes"); assert_py "the flag's history holds both flips, the newest first" "$r" "[(c['enabled'],c['changedBy']) for c in rows['changes']]==[(False,'adjutant'),(True,'adjutant')] and rows['changes'][0]['changedAt']>=rows['changes'][1]['changedAt']"
r=$(req adjutant GET "$API/commendations"); check "the desk is dark again on the first instance" 404 "$r"
r=$(req pilot GET "$API/pilot-cards?columns=userId,commendations"); check "and the card's field is unknown again" 400 "$r"
if [ -n "$SECOND_PID" ]; then
  tries=0; for i in $(seq 1 40); do tries=$i; r=$(req adjutant.2 GET "$API2/commendations"); [ "${r##*$'\n'}" = 404 ] && break; sleep 0.25; done
  check "and on the second instance at its next request (try $tries)" 404 "$r"
fi

# ---- one channel: a role given reaches the second process ----
# The signals document that carried the flip carries the permission policy too. The marshal
# gives the cadet the Harbormaster role at Anvil through the method the crew's generated
# management serves in the sector (AssignCrewSectorRole, an Execute grant SectorMarshal holds
# for every role but its own): the crew engine that wrote announces the policy kind, the second
# process's engine rereads its policy on the signal, and the cadet's next request there is
# served with no restart and without the engine's one-minute heartbeat; the role taken away,
# both refuse again. On the way the border holds: the cadet cannot give herself a role, the
# marshal cannot mint a marshal, and Bastion does not exist for the marshal.
# Demonstrates: live.signals, auth.generated-identity.
role() { echo "{\"userId\":\"$1\",\"role\":\"$2\"}"; }
r=$(req cadet GET "$ANVIL/ships"); check "the cadet holds no List on Ships" 403 "$r"
r=$(req marshal GET "$ANVIL/crew-sector-users"); check "the marshal lists the sector's crew (List on CrewSectorUsers)" 200 "$r"
assert_py "the list names the cadet's account by the fixed id the bootstrap created it under: the id the role methods take" "$r" "[u['id'] for u in rows if u['username']=='cadet']==['$CADET_ID']"
r=$(req marshal GET "$ANVIL/crew-sector-user-roles"); check "and the roles they hold there (List on CrewSectorUserRoles)" 200 "$r"
assert_py "Hollis holds Harbormaster, the cadet does not" "$r" "'Harbormaster' in [h['role'] for h in rows if h['username']=='harbormaster'] and 'Harbormaster' not in [h['role'] for h in rows if h['username']=='cadet']"
r=$(req cadet POST "$ANVIL/assign-crew-sector-role" "$(role "$CADET_ID" Harbormaster)"); check "the cadet cannot give herself a role: no Execute on AssignCrewSectorRole" 403 "$r"
r=$(req marshal POST "$ANVIL/assign-crew-sector-role" "$(role "$CADET_ID" SectorMarshal)"); check "the marshal cannot mint a marshal: the grant's condition new.role != 'SectorMarshal'" 403 "$r"
r=$(req marshal POST "$API/sectors/$BASTION_ID/assign-crew-sector-role" "$(role "$CADET_ID" Harbormaster)"); check "Bastion does not exist for the marshal: the concealed-sector guard" 404 "$r"
if [ -n "$SECOND_PID" ]; then
  login_second cadet
  r=$(req cadet.2 GET "$API2/sectors/$ANVIL_ID/ships"); check "nor on the second instance" 403 "$r"
fi
r=$(req marshal POST "$ANVIL/assign-crew-sector-role" "$(role "$CADET_ID" Harbormaster)"); check "the marshal gives the cadet the Harbormaster role at Anvil" 204 "$r"
r=$(req marshal GET "$ANVIL/crew-sector-user-roles"); assert_py "the sector's list of the roles held carries it" "$r" "'Harbormaster' in [h['role'] for h in rows if h['username']=='cadet']"
r=$(req cadet GET "$ANVIL/ships"); check "the instance that wrote serves her the fleet board at once" 200 "$r"
if [ -n "$SECOND_PID" ]; then
  tries=0; for i in $(seq 1 40); do tries=$i; r=$(req cadet.2 GET "$API2/sectors/$ANVIL_ID/ships"); [ "${r##*$'\n'}" = 200 ] && break; sleep 0.25; done
  check "the second instance serves her the fleet board at its next request: the policy kind's signal, not the one-minute heartbeat (answered on try $tries)" 200 "$r"
fi
r=$(req marshal POST "$ANVIL/remove-crew-sector-role" "$(role "$CADET_ID" Harbormaster)"); check "the marshal takes the role away" 204 "$r"
r=$(req cadet GET "$ANVIL/ships"); check "refused again on the instance that wrote" 403 "$r"
if [ -n "$SECOND_PID" ]; then
  tries=0; for i in $(seq 1 40); do tries=$i; r=$(req cadet.2 GET "$API2/sectors/$ANVIL_ID/ships"); [ "${r##*$'\n'}" = 403 ] && break; sleep 0.25; done
  check "and on the second instance at its next request (try $tries)" 403 "$r"
fi

# ---- a sector charted at run time: the invitation makes it, the roster keeps up ----
# Sectors is the tenant record (@tenant): its rows are the sectors every sector-scoped URL
# names, and every instance holds a roster of them that the generated guard asks first.
# Nobody creates a sector directly: a create operation on Sectors is refused, whoever
# sends it and whatever they hold, and says how a sector is made. The surveyor, who holds
# Create and Update on Sectors and the invitation's method, brings sector Dawn in by
# inviting the person who will run it (the crew auth's generated InviteCrewSector). The
# invitation carries Dawn's details as she entered them, held to the rules the record's
# create applies when it is sent, and names no sector, since none exists yet. The mailed
# message carries the application's name and the link and nothing of the sector; the
# invitation page shows the sector's name and the invited address; and the surveyor reads
# the invitation that waits, with its details, in the generated list. The founder follows
# the link and signs up with a password. That first sign-in makes Dawn from the details,
# under an id the record's create generates, and seats her as its marshal (SectorMarshal,
# the role SectorAdministratorRoles names) in the transaction that consumes the
# invitation; she enters nothing, and Dawn has no directory, since a password is no
# organization's. The instance that took the sign-in adds Dawn to its roster after the
# commit and signals the tenants kind, so the surveyor's chart lights Dawn and Dawn's
# wings answer her with no restart, no migrate job and no new login; the marshal's chart
# does not light it and Dawn answers her as a sector that does not exist; the client's
# portal, whose directory role is held in every sector, opens Dawn at once, as the
# governor and the archivist see it with nothing written for them; and the second process
# serves Dawn at its next request, its roster reloaded on the signal rather than at the
# five-minute backstop.
# Demonstrates: tenancy.run-time-tenant, tenancy.invited-tenant, tenancy.creator-seat.
r=$(req surveyor GET "$API/user-domains"); assert_py "the surveyor's chart lights every charted sector: SectorCrew held in every sector, and Bastion, directory only, admits her, since she signed in through the persona sign-in, Bastion's directory" "$r" "$OPEN == sorted(['$ANVIL_ID','$BASTION_ID','$CINDER_ID']) and $UNAVAILABLE == {}"
r=$(req surveyor GET "$API/sectors"); assert_py "Dawn is not on the chart yet: the sector list carries the three seeded sectors" "$r" "[s['name'] for s in rows]==['Anvil','Bastion','Cinder']"
if [ -n "$SECOND_PID" ]; then
  login_second surveyor
  r=$(req surveyor.2 GET "$API2/sectors"); assert_py "nor on the second process" "$r" "[s['name'] for s in rows]==['Anvil','Bastion','Cinder']"
fi
DAWN_DETAILS='"sectorName":"Dawn","sectorRegion":"Outer frontier","sectorEstablished":"2226-10-02"'
r=$(req surveyor PATCH "$API/resources" '[{"op":"add","path":"/sectors","value":{"name":"Dawn","region":"Outer frontier","established":"2226-10-02"}}]'); check "nobody creates a sector directly: the surveyor's create operation is refused, her Create on Sectors notwithstanding" 400 "$r"
assert_py "and the refusal says how a sector is made" "$r" "rows['message']=='a sector is not created directly: invite one person, and the sector is made when that person first signs in'"
r=$(req marshal POST "$API/invite-crew-sector" '{"email":"founder@dawn.example",'"$DAWN_DETAILS"'}'); check "the marshal may not invite a sector: she holds neither the method nor Create on Sectors" 403 "$r"
r=$(req surveyor POST "$API/invite-crew-sector" '{"email":"founder@dawn.example","sectorName":"Anvil","sectorRegion":"Outer frontier","sectorEstablished":"2226-10-02"}'); check "details the record's create would refuse are refused when the invitation is sent: a sector named Anvil exists" 409 "$r"
assert_py "saying which detail, and what to do" "$r" "rows['message']=='a sector with the name Anvil already exists: give the new one another'"
r=$(req surveyor POST "$API/invite-crew-sector" '{"email":"founder@dawn.example","sectorDirectoryOnly":true,'"$DAWN_DETAILS"'}'); check "the surveyor may not send one that says directory only: her grant on the method holds only while the invitation does not say it" 403 "$r"
r=$(req surveyor POST "$API/invite-crew-sector" '{"email":"founder@dawn.example","defaultRole":"SectorCrew",'"$DAWN_DETAILS"'}'); check "nor one that names a starting role: she gives no role to a person directly, so she names none here" 403 "$r"
r=$(req surveyor POST "$API/invite-crew-sector" '{"email":"founder@dawn.example",'"$DAWN_DETAILS"'}'); check "the surveyor invites the person who will run Dawn (the method's grant and Create on Sectors)" 200 "$r"
assert_py "the answer names the invitation and says its message went" "$r" "$UUID(rows['id']) and rows['sent'] is True"
r=$(req surveyor GET "$API/sectors"); assert_py "no sector is made yet: Dawn exists when the invited person first signs in" "$r" "[s['name'] for s in rows]==['Anvil','Bastion','Cinder']"
r=$(req surveyor GET "$API/crew-invited-sectors"); assert_py "the invitation waits with Dawn's details, each shown where the reader may list it on Sectors" "$r" "[(i['email'],i.get('sectorName'),i.get('sectorRegion'),i.get('sectorEstablished'),i.get('sectorDirectoryOnly')) for i in rows]==[('founder@dawn.example','Dawn','Outer frontier','2226-10-02',False)]"
r=$(req marshal GET "$API/crew-invited-sectors"); check "the list of invited sectors is not the marshal's to read" 403 "$r"
# The mail is the log in development: the walkthrough reads the message as the founder
# reads her mail, and takes the link's token from it.
DAWN_MAIL=$(invitation_mailed founder@dawn.example "$LOG")
if echo "$DAWN_MAIL" | grep -q 'subject "You are invited to Lodestar"' && ! echo "$DAWN_MAIL" | grep -q 'Dawn\|Outer frontier\|2226'; then
  echo "PASS  the mailed message names the application and carries the link, and says nothing of the sector"
else
  echo "FAIL  the mailed message: $(echo "$DAWN_MAIL" | head -c 300)"; fails=$((fails + 1))
fi
DAWN_TOKEN=$(echo "$DAWN_MAIL" | grep -ao 'invitation=[A-Za-z0-9_-]*' | head -1 | cut -d= -f2)
curl -s -L -c "$S/founder.jar" -b "$S/founder.jar" -o /dev/null "$API/user/session"
r=$(req founder POST "$API/user/invitation" '{"token":"'"$DAWN_TOKEN"'"}'); check "the founder follows the mailed link, signed in as nobody: the invitation page opens" 200 "$r"
assert_py "and shows the sector's name and the invited address, a sector that has no id yet" "$r" "rows['tenantName']=='Dawn' and rows['email']=='founder@dawn.example' and rows['newTenant'] is True and 'tenantId' not in rows"
r=$(req founder POST "$API/user/invitation/sign-up" '{"username":"founder","password":"orbit-and-anchor"}'); check "she signs up with a password, and enters nothing of the sector" 200 "$r"
second_factor founder "$API" founder@dawn.example "$LOG"
r=$(req founder GET "$API/user/session"); assert_py "and is signed in once the mailed code is entered" "$r" "rows['authenticated'] and rows['username']=='founder'"
r=$(req surveyor GET "$API/sectors"); assert_py "her first sign-in made Dawn from the details the surveyor entered: the sector list carries it, in name order" "$r" "[s['name'] for s in rows]==['Anvil','Bastion','Cinder','Dawn'] and [(s['region'],s['established']) for s in rows if s['name']=='Dawn']==[('Outer frontier','2226-10-02')]"
DAWN_ID=$(body "$r" | py "print([s['id'] for s in rows if s['name']=='Dawn'][0])")
DAWN=$API/sectors/$DAWN_ID
r=$(req founder GET "$API/user-domains"); assert_py "the founder's chart lights Dawn, and Dawn alone" "$r" "[d['domain'] for d in rows] == ['$DAWN_ID']"
r=$(req founder GET "$DAWN/crew-sector-user-roles"); check "the acceptance made her Dawn's marshal: Dawn's list of the roles held answers her" 200 "$r"
assert_py "and carries her SectorMarshal" "$r" "[h['role'] for h in rows if h['username']=='founder']==['SectorMarshal']"
r=$(req founder GET "$DAWN/sector-directories"); assert_py "Dawn has no directory: she accepted with a password, which is no organization's" "$r" "rows==[]"
r=$(req surveyor GET "$API/crew-invited-sectors"); assert_py "the accepted invitation no longer waits" "$r" "rows==[]"
r=$(req surveyor GET "$API/user-domains"); assert_py "the surveyor's chart lights Dawn at once: no restart, no migrate job, no new login" "$r" "$OPEN == sorted(['$ANVIL_ID','$BASTION_ID','$CINDER_ID','$DAWN_ID'])"
r=$(req surveyor GET "$DAWN/wings"); check "Dawn's wings answer her: SectorCrew, held in every sector, reached Dawn with nothing written" 200 "$r"
assert_py "an empty wing list: Dawn is charted, not yet crewed" "$r" "rows == []"
r=$(req surveyor PATCH "$API/resources" '[{"op":"patch","path":"/sectors/'"$DAWN_ID"'","value":{"region":"Far frontier"}}]'); check "the surveyor corrects Dawn's region (Update on Sectors)" 200 "$r"
r=$(req marshal GET "$API/user-domains"); assert_py "the marshal's chart does not light Dawn" "$r" "[d['domain'] for d in rows] == ['$ANVIL_ID']"
r=$(req marshal GET "$DAWN/wings"); check "Dawn's routes answer the marshal 404: a sector that does not exist for her" 404 "$r"
r=$(req governor GET "$API/user-domains"); assert_py "the governor, marshal in every sector, sees Dawn" "$r" "[d['domain'] for d in rows] == sorted(['$ANVIL_ID','$BASTION_ID','$CINDER_ID','$DAWN_ID'])"
r=$(req governor GET "$DAWN/missions"); check "Dawn's flight deck answers the governor, empty" 200 "$r"
r=$(req archivist GET "$API/user-domains"); assert_py "the archivist, held in every sector, sees Dawn" "$r" "$OPEN == sorted(['$ANVIL_ID','$CINDER_ID','$DAWN_ID'])"
r=$(req client GET "$PORTAL/user-domains"); assert_py "cleo's portal lists Dawn at once: the directory's role is held in every sector, and every sector that is not directory only admits her however she signed in" "$r" "$OPEN == sorted(['$ANVIL_ID','$CINDER_ID','$DAWN_ID'])"
assert_py "and lists Bastion as not available: it is directory only, and its directory is not the one she came through" "$r" "$UNAVAILABLE == {'$BASTION_ID': '$THROUGH_THE_FLEET'}"
r=$(req client GET "$PORTAL/sectors/$DAWN_ID/missions"); check "Dawn's tracker opens for her, empty" 200 "$r"
if [ -n "$SECOND_PID" ]; then
  tries=0; for i in $(seq 1 40); do tries=$i; r=$(req surveyor.2 GET "$API2/sectors/$DAWN_ID/wings"); [ "${r##*$'\n'}" = 200 ] && break; sleep 0.25; done
  check "the second process serves Dawn at its next request: the tenants kind's signal, not the five-minute backstop (answered on try $tries)" 200 "$r"
  r=$(req surveyor.2 GET "$API2/user-domains"); assert_py "and her chart there lights Dawn" "$r" "$OPEN == sorted(['$ANVIL_ID','$BASTION_ID','$CINDER_ID','$DAWN_ID'])"
  kill "$SECOND_PID" 2>/dev/null; wait "$SECOND_PID" 2>/dev/null; SECOND_PID=
fi

# An invitation that says directory only is the governor's to send (the surveyor's grant
# on the method does not reach it), with the role the people of the sector's directory
# start with, and it is accepted with the organization's account alone: the page says so
# and offers no account with a password, and a sign-up with one is refused and told what
# to sign in with. Nothing is made and the invitation stands. To change an invitation's
# details, staff withdraw it and send another: the withdrawn link is dead.
FLINT_DETAILS='"sectorName":"Flint","sectorRegion":"Mid frontier","sectorEstablished":"2226-11-02"'
r=$(req governor POST "$API/invite-crew-sector" '{"email":"founder@flint.example","sectorDirectoryOnly":true,"defaultRole":"SectorCrew",'"$FLINT_DETAILS"'}'); check "the governor invites the person who will run Flint, a sector entered through its directory only, whose directory's people start as SectorCrew" 200 "$r"
FLINT_INVITATION=$(body "$r" | py "print(rows['id'])")
r=$(req governor GET "$API/crew-invited-sectors"); assert_py "the invitation waits, directory only, with the starting role" "$r" "[(i['email'],i.get('sectorName'),i.get('sectorDirectoryOnly'),i.get('defaultRole')) for i in rows]==[('founder@flint.example','Flint',True,'SectorCrew')]"
FLINT_TOKEN=$(invitation_mailed founder@flint.example "$LOG" | grep -ao 'invitation=[A-Za-z0-9_-]*' | head -1 | cut -d= -f2)
curl -s -L -c "$S/flint.jar" -b "$S/flint.jar" -o /dev/null "$API/user/session"
r=$(req flint POST "$API/user/invitation" '{"token":"'"$FLINT_TOKEN"'"}'); check "the invited person follows the mailed link" 200 "$r"
assert_py "the page says the sector is entered through its directory only, and offers no account with a password" "$r" "rows['tenantName']=='Flint' and rows['directoryOnly'] is True and rows['signUp'] is False"
r=$(req flint POST "$API/user/invitation/sign-up" '{"username":"flint-founder","password":"orbit-and-anchor"}'); check "a sign-up with a password is refused" 401 "$r"
assert_py "and told to sign in with the organization's account" "$r" "rows['code']=='organization_account_required' and rows['message'].startswith(\"This invitation is accepted with your organization's account\")"
r=$(req surveyor GET "$API/sectors"); assert_py "nothing is made: the sector list carries no Flint" "$r" "'Flint' not in [s['name'] for s in rows]"
r=$(req governor GET "$API/crew-invited-sectors"); assert_py "and the invitation stands" "$r" "[i['id'] for i in rows]==['$FLINT_INVITATION']"
r=$(req marshal POST "$API/withdraw-crew-invited-sector" '{"invitationId":"'"$FLINT_INVITATION"'"}'); check "the marshal may not withdraw it" 403 "$r"
r=$(req governor POST "$API/withdraw-crew-invited-sector" '{"invitationId":"'"$FLINT_INVITATION"'"}'); check "the governor withdraws it, to send another with other details" 204 "$r"
r=$(req governor GET "$API/crew-invited-sectors"); assert_py "the list of invited sectors no longer holds it" "$r" "rows==[]"
r=$(req flint POST "$API/user/invitation" '{"token":"'"$FLINT_TOKEN"'"}'); check "and the withdrawn link is dead" 404 "$r"

# ---- a sector of one's own: self-service creation ----
# A sector is charted two ways. The surveyor's is above. The pioneer's is self-service:
# she signed in through the crew auth's sign-up registration (any Google account, opened
# to sign-up by the governor above: a person the auth has never seen becomes a crew login
# holding no role and no sector) and names her own sector through the generated
# create-sector route, which serves a session whose sign-in method is open to sign-up,
# by the record's fields without its key (the route generates the id and answers it; a
# body that names a key is refused), which writes the row, seats her as its marshal
# (SectorMarshal, the roles the App names)
# and hands the sector to the roster, so her next request stands in it; whoever holds a
# sector already is refused, the governor included, since an administrator of one sector
# never creates another here. Sign in first, then name the sector.
# Demonstrates: tenancy.self-service, auth.open-sign-up.
r=$(req pioneer GET "$API/user/session"); assert_py "the pioneer is signed in through the sign-up registration: a crew session on no manifest" "$r" "rows['authenticated'] and rows['username']=='pioneer'"
r=$(req pioneer GET "$API/user-domains"); assert_py "her chart is dark: a crew login holding nothing" "$r" "[d['domain'] for d in rows] == []"
r=$(req surveyor GET "$API/sectors"); assert_py "Ember does not exist: the sector list carries no Ember" "$r" "'Ember' not in [s['name'] for s in rows]"
r=$(req marshal POST "$API/create-sector" '{"name":"Ember","region":"Near frontier","established":"2226-10-20"}'); check "the marshal holds Anvil and is refused: only a person holding no sector charts one here" 403 "$r"
r=$(req governor POST "$API/create-sector" '{"name":"Ember","region":"Near frontier","established":"2226-10-20"}'); check "the governor, marshal in every sector, is refused too: an administrator of one sector never creates another here" 403 "$r"
r=$(req pioneer POST "$API/create-sector" '{"region":"Near frontier","established":"2226-10-20"}'); check "a body without the name is refused her" 400 "$r"
r=$(req pioneer POST "$API/create-sector" '{"id":"ember","name":"Ember","region":"Near frontier","established":"2226-10-20"}'); check "a body that names a key is refused her: the route generates it" 400 "$r"
r=$(req pioneer POST "$API/create-sector" '{"name":"Ember","region":"Near frontier","established":"2226-10-20"}'); check "the pioneer charts sector Ember: the row, her marshal's seat and the roster in one call" 200 "$r"
assert_py "answered the id the route generated for Ember" "$r" "str(__import__('uuid').UUID(rows['id']))==rows['id']"
EMBER_ID=$(body "$r" | py "print(rows['id'])")
EMBER=$API/sectors/$EMBER_ID
r=$(req pioneer GET "$API/user-domains"); assert_py "her chart lights Ember at once: seated as its marshal before the route answered" "$r" "[d['domain'] for d in rows] == ['$EMBER_ID']"
r=$(req pioneer GET "$EMBER/missions"); check "Ember's flight deck answers her, empty" 200 "$r"
assert_py "an empty flight deck: Ember is charted, not yet flown" "$r" "rows == []"
r=$(req pioneer GET "$EMBER/sector-directories"); assert_py "Ember has no directory: a sector charted by sign-up takes none, whichever way its maker signed in, and Ember admits her as it admits a password (tenancy.creator-directory)" "$r" "rows==[]"
r=$(req pioneer GET "$API/user/session"); assert_py "her session names no directory for the Sign-in page to offer" "$r" "'directory' not in rows"
r=$(req pioneer POST "$EMBER/take-sector-directory" '{}'); check "her call to make the account she signed in with Ember's directory, with the sector's own method, is refused" 409 "$r"
assert_py "saying a personal Google account is not an organization's directory, and what to sign in with" "$r" "'A personal Google account is not an organization' in rows['message'] and 'Google Workspace or Microsoft Entra' in rows['message']"
r=$(req pioneer POST "$API/create-sector" '{"name":"Ember Two","region":"Near frontier","established":"2226-10-21"}'); check "a second sector is refused her: one sector per person" 403 "$r"
r=$(req surveyor GET "$API/sectors"); assert_py "the sector list carries Ember, in name order" "$r" "[s['name'] for s in rows]==['Anvil','Bastion','Cinder','Dawn','Ember']"
r=$(req marshal GET "$EMBER/missions"); check "Ember's routes answer the marshal 404: a sector that does not exist for her" 404 "$r"
r=$(req governor GET "$API/user-domains"); assert_py "the governor sees Ember with nothing written for him" "$r" "[d['domain'] for d in rows] == sorted(['$ANVIL_ID','$BASTION_ID','$CINDER_ID','$DAWN_ID','$EMBER_ID'])"
r=$(req client GET "$PORTAL/user-domains"); assert_py "cleo's portal lists Ember at once" "$r" "$OPEN == sorted(['$ANVIL_ID','$CINDER_ID','$DAWN_ID','$EMBER_ID'])"

# ---- who may enter a sector: the declaration ----
# Who may enter a sector is the record's declaration, data of the application: the
# sector's directory (SectorDirectories, one row at most: a sign-in method and the
# connection its identities carry) and whether its people enter through it only
# (Sectors.directoryOnly, turned by the sector's marshal with MakeSectorDirectoryOnly and
# EndSectorDirectoryOnly). A
# sector has one directory and a directory belongs to one
# sector: the seed makes the fleet's Google Workspace (google, example) Cinder's, and
# makes Bastion directory only with the persona provider of the test environments (oidc,
# persona) as its directory. A sector's sign-in settings restrict its own door alone: a
# session reaches every sector that seats the person, except a sector that is directory
# only and whose directory is not the one they signed in through, which stays on the chart
# listed as not available, with the reason. The sign-in rule (signin.TenantPolicy, on both auths)
# reads the declaration in the sign-in's transaction, and the chart reads the roster's
# copy, reloaded after every write, so a declaration decides the next request.
# The rigger, by password, holding SectorCrew in Anvil and Bastion and no global role,
# charts Anvil alone, with Bastion not available; the bosun, whose only sector is Bastion, is
# refused at sign-in naming the rule; the navigator, through the fleet's directory, charts
# every sector that seats him and is not directory only, Anvil among them though the
# directory is Cinder's. Nobody types a directory in: the governor, marshal in every sector
# and signed in with a password, is refused with how a directory is set, and a request
# that names a method and a connection is refused. The navigator, made a marshal and a
# super administrator, is signed in through the Workspace: he is refused a second sector
# for it and a second directory for Bastion, removes it from Cinder, makes it Anvil's with
# the sector's own method, which names no directory, and is refused removing Bastion's
# while Bastion is directory only. The switch is the sector's own, a method in the
# sector's scope that its
# marshal runs; the Sectors record, which headquarters writes, shows the flag and takes
# no write of it. Turning it off is plain: the governor, a marshal in every sector, does
# it by password, the rigger's chart lights Bastion and the bosun signs in. Turning it on
# is held to three rules, each refusal a sentence that says what to do: the sector has its
# directory, the person is signed in through that directory themselves, and the person
# has a password of their own, their way back in if the directory has a problem. The
# governor, by password, is refused on the method and on the read a page asks first; the
# rookie, a persona signed in through the persona provider and made a marshal of Bastion,
# has never had a password, is refused until he chooses one on a code mailed to his
# confirmed address, is then told what it would do, the sentence, the count and the people
# it names to someone who lists the sector's people, and turns it on. While it is on,
# Bastion's list of its people says who it keeps out, and a marshal of Bastion itself
# keeps a way in: the rigger, made one, enters with the password and code she signed in
# with, and is kept out again at her next request once the role is taken back. The
# navigator makes the Workspace Cinder's again, and the governor takes the roles back. A
# super administrator, the governor, keeps every sector throughout: no sector's sign-in
# settings shut him out. The directory's row
# carries a default seat (SectorDirectory.DefaultSeat), the role a person is given when
# they sign in through the directory and hold nothing in the sector, at every sign-in:
# Cinder's named SectorCrew, which seated the
# navigator; a row set from a sign-in names none until the governor names one, and he
# clears it with an explicit null, the way the Sign-in page's picker does, under Update on
# the row.
# Demonstrates: tenancy.declaration, tenancy.directory-only, tenancy.default-seat.
login rigger
r=$(req rigger GET "$API/user-domains"); assert_py "the rigger's chart lights Anvil alone: Bastion admits its people through its directory only, and she came by password" "$r" "$OPEN == ['$ANVIL_ID']"
assert_py "and lists Bastion as not available, with the reason: she holds a seat there" "$r" "$UNAVAILABLE == {'$BASTION_ID': '$BY_PASSWORD'}"
r=$(req rigger GET "$API/sectors/$BASTION_ID/wings"); check "Bastion answers her as a sector that does not exist" 404 "$r"
r=$(req rigger GET "$ANVIL/wings"); check "Anvil's wings answer her" 200 "$r"
rm -f "$S/bosun.jar"; curl -s -L -c "$S/bosun.jar" -b "$S/bosun.jar" -o /dev/null "$API/user/session"
r=$(curl -s -c "$S/bosun.jar" -b "$S/bosun.jar" -H "X-XSRF-TOKEN: $(xsrf bosun)" -H 'Content-Type: application/json' -d '{"username":"bosun","password":"follow-the-lodestar-home"}' -w '\n%{http_code}' "$API/user/password/login")
check "the bosun, whose only sector is Bastion, is refused at sign-in" 401 "$r"
assert_py "naming the rule: directory_only" "$r" "rows['code']=='directory_only'"
r=$(req governor POST "$API/assign-crew-role" '{"username":"navigator","role":"Pilot","everyDomain":true}'); check "a role is given to an account, named by its id: a body that names the person by username is refused" 400 "$r"
r=$(req governor POST "$API/assign-crew-role" '{"userId":"f0000000-0000-4000-8000-0000000000ff","role":"Pilot","everyDomain":true}'); check "and an id no account holds is refused: a role is held by an account" 404 "$r"
r=$(req governor POST "$API/assign-crew-role" "{\"userId\":\"$NAVIGATOR_ID\",\"role\":\"Pilot\",\"everyDomain\":true}"); check "the governor gives the navigator the Pilot role in every sector, by the id of his account" 204 "$r"
r=$(req navigator GET "$API/user-domains"); assert_py "the navigator, through the fleet's directory, charts every sector that seats him and is not directory only: the directory is Cinder's, and Anvil, Dawn and Ember admit him however he signed in" "$r" "$OPEN == sorted(['$ANVIL_ID','$CINDER_ID','$DAWN_ID','$EMBER_ID'])"
assert_py "and Bastion, directory only, is closed to a session that came through another sector's directory" "$r" "$UNAVAILABLE == {'$BASTION_ID': '$THROUGH_THE_FLEET'}"
r=$(req navigator GET "$API/sectors/$BASTION_ID/wings"); check "Bastion answers him as a sector that does not exist" 404 "$r"
r=$(req governor GET "$API/user-domains"); assert_py "the governor keeps every sector, Bastion among them by password, with none listed as not available: a super administrator, whom no sector's sign-in settings shut out" "$r" "$OPEN == sorted(['$ANVIL_ID','$BASTION_ID','$CINDER_ID','$DAWN_ID','$EMBER_ID']) and $UNAVAILABLE == {}"
r=$(req governor GET "$ANVIL/sector-directories"); assert_py "Anvil has no directory: the fleet's Google Workspace is Cinder's, and a directory belongs to one sector" "$r" "rows==[]"
r=$(req governor GET "$API/sectors/$CINDER_ID/sector-directories"); assert_py "Cinder's directory is the fleet's Google Workspace, example, and its row names SectorCrew as its default seat" "$r" "[(d['method'],d['connection'],d.get('defaultSeat')) for d in rows]==[('google','example','SectorCrew')]"
CINDER_DIRECTORY=$(body "$r" | py "print(rows[0]['id'])")
r=$(req governor GET "$API/sectors/$BASTION_ID/sector-directories"); assert_py "Bastion's directory is the persona provider of the test environments, with no default seat: a sector that is directory only has the directory it is only of" "$r" "[(d['method'],d['connection'],d.get('defaultSeat')) for d in rows]==[('oidc','persona',None)]"
BASTION_DIRECTORY=$(body "$r" | py "print(rows[0]['id'])")
TAKE_ANVILS="$ANVIL/take-sector-directory"
r=$(req rigger POST "$TAKE_ANVILS" '{}'); check "the rigger holds no grant on the sector's method that takes its directory" 403 "$r"
r=$(req governor GET "$API/user/session"); assert_py "the governor's session names no directory: he signed in with a password" "$r" "'directory' not in rows"
r=$(req governor POST "$TAKE_ANVILS" '{}'); check "the governor, marshal in every sector, is refused making a directory Anvil's: nobody types a directory in, and he is signed in through none" 409 "$r"
assert_py "and the refusal says how a directory is set" "$r" "'You are signed in with a password. A directory is set by signing in through it' in rows['message']"
r=$(req governor PATCH "$API/resources" '[{"op":"add","path":"/sectors/'"$ANVIL_ID"'/sector-directories","value":{"method":"google","connection":"example"}}]'); check "the record's own create, which names a method and a connection, is refused: the record takes neither, and a directory is taken by the sector's own method" 400 "$r"
r=$(req navigator GET "$API/user/session"); assert_py "the navigator's session names the organization's directory he came through, which is what the Sign-in page offers to make the sector's" "$r" "rows['directory']=={'method':'google','connection':'example'}"
r=$(req governor POST "$API/assign-crew-role" "{\"userId\":\"$NAVIGATOR_ID\",\"role\":\"SectorMarshal\",\"everyDomain\":true}"); check "the governor makes the navigator a marshal in every sector" 204 "$r"
r=$(req navigator POST "$TAKE_ANVILS" '{}'); check "the navigator, a marshal at Anvil, is refused making the fleet's Workspace Anvil's: it is Cinder's, and a directory belongs to one sector" 409 "$r"
assert_py "and the refusal says what to do" "$r" "'Google Workspace example already has a sector here, and a directory belongs to one sector' in rows['message'] and 'administrator to invite you' in rows['message']"
r=$(req governor GET "$ANVIL/sector-directories"); assert_py "Anvil still has no directory" "$r" "rows==[]"
r=$(req navigator POST "$API/sectors/$CINDER_ID/take-sector-directory" '{}'); check "and refused making it Cinder's a second time: a sector has one directory" 409 "$r"
assert_py "since it is the sector's directory already" "$r" "'Google Workspace example is already this sector' in rows['message']"
r=$(req governor POST "$API/assign-crew-role" "{\"userId\":\"$NAVIGATOR_ID\",\"role\":\"SuperAdministrator\"}"); check "the governor makes the navigator a super administrator, which only a super administrator gives: the one person who enters a sector whatever its sign-in settings say" 204 "$r"
r=$(req navigator GET "$API/user-domains"); check "giving the role ends nothing: the session he holds, through the fleet's directory, answers as before" 200 "$r"
assert_py "and that session is a super administrator's from then on: his chart lights every sector, Bastion among them, with none listed as not available" "$r" "$OPEN == sorted(['$ANVIL_ID','$BASTION_ID','$CINDER_ID','$DAWN_ID','$EMBER_ID']) and $UNAVAILABLE == {}"
r=$(req navigator POST "$API/sectors/$BASTION_ID/take-sector-directory" '{}'); check "the navigator is refused making the Workspace Bastion's: Bastion has its directory, and a sector has one" 409 "$r"
assert_py "and the refusal names the directory it has and what to do" "$r" "'This sector already has a directory, OpenID Connect provider Persona. A sector has one directory: remove it first to set another.' in rows['message']"
r=$(req navigator PATCH "$API/resources" "[{\"op\":\"remove\",\"path\":\"/sectors/$CINDER_ID/sector-directories/$CINDER_DIRECTORY\"}]"); check "the navigator removes Cinder's directory: the Workspace is free for another sector" 200 "$r"
r=$(req governor GET "$API/sectors/$CINDER_ID/crew-sector-user-roles"); assert_py "the role the directory gave him at Cinder stands once the directory is removed" "$r" "'SectorCrew' in [h['role'] for h in rows if h['username']=='navigator']"
r=$(req navigator POST "$TAKE_ANVILS" '{}'); check "the navigator makes the directory he is signed in through Anvil's, with the sector's own method, which names no directory" 200 "$r"
r=$(req governor GET "$ANVIL/sector-directories"); assert_py "Anvil's directory is the fleet's Workspace, taken from his session, and its row names no default seat" "$r" "[(d['method'],d['connection'],d.get('defaultSeat')) for d in rows]==[('google','example',None)]"
ANVIL_DIRECTORY=$(body "$r" | py "print(rows[0]['id'])")
r=$(req rigger GET "$API/user-domains"); assert_py "a directory closes its sector to nobody: the rigger, by password, still charts Anvil" "$r" "$OPEN == ['$ANVIL_ID']"
REMOVE_BASTIONS="[{\"op\":\"remove\",\"path\":\"/sectors/$BASTION_ID/sector-directories/$BASTION_DIRECTORY\"}]"
r=$(req navigator PATCH "$API/resources" "$REMOVE_BASTIONS"); check "removing the directory of a sector that is directory only is refused: its people enter through it alone" 409 "$r"
assert_py "and the refusal says what to do first" "$r" "'This sector is directory only' in rows['message'] and 'Turn directory only off first, then remove the directory.' in rows['message']"
r=$(req governor GET "$API/sectors/$BASTION_ID/sector-directories"); assert_py "Bastion keeps its directory" "$r" "len(rows)==1"
# The switch. It is the sector's own: its marshal turns it with the sector's two methods
# (MakeSectorDirectoryOnly and EndSectorDirectoryOnly, in the sector's scope) and reads
# it in the sector, and the global Sectors record shows the flag and never writes it.
# Turning it on warns first: asked for its warning, the method says what the call would
# do and saves nothing. While it is on, Bastion's list of its people says who it keeps
# out, and the warning has nothing to turn on.
KEPT_OUT="Has not signed in through this sector's directory, so cannot enter while this sector is directory only"
r=$(req governor GET "$API/sectors/$BASTION_ID/crew-sector-users?limit=200"); assert_py "Bastion's list of its people keeps the rigger, whose row says she cannot enter while Bastion is directory only: the list keeps everyone who holds a role there, whether or not they can sign in" "$r" "[u.get('cannotEnter') for u in rows if u['username']=='rigger']==[\"$KEPT_OUT\"]"
assert_py "the bosun's and the pilot's rows say so too, and the governor's, a super administrator, says nothing" "$r" "[u.get('cannotEnter') for u in rows if u['username'] in ('bosun','pilot')]==[\"$KEPT_OUT\",\"$KEPT_OUT\"] and [u.get('cannotEnter') for u in rows if u['username']=='governor']==[None]"
MAKE_ONLY="$API/sectors/$BASTION_ID/make-sector-directory-only"
END_ONLY="$API/sectors/$BASTION_ID/end-sector-directory-only"
r=$(req governor GET "$API/sectors/$BASTION_ID/sign-in-settings"); assert_py "the governor, a marshal in every sector, reads Bastion's switch in the sector: it is on" "$r" "rows['directoryOnly'] is True"
r=$(warning governor "$MAKE_ONLY" '{}'); check "asked what turning it on would do while it is on, the warning is refused: there is nothing to turn on" 409 "$r"
assert_py "and says so, naming neither Bastion's directory nor its people" "$r" "rows['message']=='This sector is directory only already: only people who sign in through its directory enter it. There is nothing to turn on.'"
r=$(warning governor "$END_ONLY" '{}'); check "turning it off declares no warning: a request for one is refused, and runs nothing" 400 "$r"
r=$(req governor POST "$END_ONLY" '{}'); check "the governor turns Bastion's directory only off with the sector's method, which is plain and held to no rule: while the switch is on Bastion answers the people it admits, and no sector's sign-in settings shut a super administrator out (Execute on EndSectorDirectoryOnly in the sector)" 200 "$r"
r=$(req governor GET "$API/sectors/$BASTION_ID/sign-in-settings"); assert_py "and the switch reads off" "$r" "rows['directoryOnly'] is False"
r=$(req governor PATCH "$API/resources" '[{"op":"patch","path":"/sectors/'"$BASTION_ID"'","value":{"directoryOnly":true}}]'); check "the Sectors record shows the flag and never writes it: a patch of the record that carries it is refused, a super administrator's included" 400 "$r"
r=$(req governor GET "$API/sectors/$BASTION_ID/sign-in-settings"); assert_py "and nothing was written" "$r" "rows['directoryOnly'] is False"
r=$(req rigger GET "$API/user-domains"); assert_py "the rigger's chart lights Bastion at once, with nothing listed as not available" "$r" "$OPEN == ['$ANVIL_ID','$BASTION_ID'] and $UNAVAILABLE == {}"
r=$(req governor GET "$API/sectors/$BASTION_ID/crew-sector-users?limit=200"); assert_py "and no row of Bastion's people says anything while it is off" "$r" "all(u.get('cannotEnter') is None for u in rows)"
r=$(curl -s -c "$S/bosun.jar" -b "$S/bosun.jar" -H "X-XSRF-TOKEN: $(xsrf bosun)" -H 'Content-Type: application/json' -d '{"username":"bosun","password":"follow-the-lodestar-home"}' -w '\n%{http_code}' "$API/user/password/login")
check "and the bosun's password is taken, the sign-in waiting for its code" 200 "$r"
second_factor bosun "$API" bosun@fleet.example "$LOG"
r=$(req bosun GET "$API/user/session"); assert_py "and the bosun signs in" "$r" "rows['authenticated'] and rows['username']=='bosun'"
# Turning it on is held to its rules. The governor holds the grant and signed in with a
# password: he is not signed in through Bastion's directory.
NOT_THROUGH_IT='Directory only is turned on by a person who is signed in through this sector'"'"'s directory, OpenID Connect provider Persona: that shows the directory works, and that you will not shut yourself out. You signed in with a password. Sign in through OpenID Connect provider Persona and try again.'
r=$(warning governor "$MAKE_ONLY" '{}'); check "the governor asks what turning it on would do, and is refused: he is not signed in through Bastion's directory" 409 "$r"
assert_py "in a sentence that says why, and what to do" "$r" "rows['message']==\"$NOT_THROUGH_IT\""
r=$(req governor POST "$MAKE_ONLY" '{}'); check "and the method is refused the same way: turning directory only on takes a person signed in through the sector's directory" 409 "$r"
assert_py "in the same words" "$r" "\"$NOT_THROUGH_IT\" in rows['message']"
r=$(req rigger GET "$API/user-domains"); assert_py "nothing was written: the rigger still charts Bastion" "$r" "$OPEN == ['$ANVIL_ID','$BASTION_ID']"
r=$(warning governor "$API/sectors/$DAWN_ID/make-sector-directory-only" '{}'); check "a sector with no directory cannot be directory only: Dawn has none" 409 "$r"
assert_py "and the refusal says to set its directory first" "$r" "'This sector has no directory, so it cannot be directory only: nobody could enter it. Set its directory first' in rows['message']"
r=$(req governor POST "$API/sectors/$DAWN_ID/make-sector-directory-only" '{}'); check "and the method is refused the same way" 409 "$r"
r=$(warning rigger "$MAKE_ONLY" '{}'); check "the rigger holds no grant on the sector's method: its warning is refused by her grants, before any rule answers" 403 "$r"
r=$(req rigger POST "$MAKE_ONLY" '{}'); check "and so is the method" 403 "$r"
# The rookie is a persona of the cast: his session came through the persona provider,
# Bastion's directory. Made a marshal of Bastion, he holds the sector's method and is
# signed in through its directory.
login_persona rookie
r=$(req rookie GET "$API/user/session"); assert_py "the rookie is signed in through the persona provider, an organization's directory to the sign-in rule" "$r" "rows['authenticated'] and rows['username']=='rookie' and rows['directory']=={'method':'oidc','connection':'persona'}"
r=$(req governor GET "$API/crew-session-users?limit=200"); ROOKIE_ID=$(body "$r" | py "print([u['id'] for u in rows if u['username']=='rookie'][0])")
r=$(warning rookie "$MAKE_ONLY" '{}'); check "a cadet holds no grant on the sector's method: refused by his grants, though he is signed in through its directory" 403 "$r"
r=$(req governor POST "$API/assign-crew-role" "{\"userId\":\"$ROOKIE_ID\",\"role\":\"SectorMarshal\",\"domain\":\"$BASTION_ID\"}"); check "the governor makes the rookie a marshal of Bastion alone: headquarters names a sector's marshal, which a marshal cannot" 204 "$r"
# Turning it on takes a person who has a password of their own: a marshal of a
# directory-only sector enters it with a password and a code sent to their email, and
# that is the way back in if the directory has a problem. The rookie has only ever
# signed in through the persona provider, so the warning, the dry run and the method
# refuse him until he chooses a password on Your account: a code is mailed to his
# confirmed address (the log, in development) and sets the password. No password is set
# without the code, and an account that has one is refused the code. In development the
# persona provider is simulated and vouches for him under his login name, which no
# message can be sent to, so his account is told it has no confirmed address, and he
# adds one and confirms it from the link mailed to it before the code is sent.
NO_PASSWORD='Directory only is turned on by a person who has a password: an administrator of this sector enters it with a password and a code sent to their email, and that is the way back in if the directory has a problem. Choose a password on Your account first, then try again.'
r=$(warning rookie "$MAKE_ONLY" '{}'); check "the rookie, Bastion's marshal and signed in through its directory, asks what turning it on would do, and is refused: he has no password" 409 "$r"
assert_py "in a sentence that says why, and what to do" "$r" "rows['message']==\"$NO_PASSWORD\""
r=$(dryrun rookie POST "$MAKE_ONLY" '{}'); check "the dry run is refused the same way" 409 "$r"
r=$(req rookie POST "$MAKE_ONLY" '{}'); check "and so is the method" 409 "$r"
r=$(req rookie POST "$API/user/first-password" '{"code":"000000","password":"follow-the-lodestar-home"}'); check "no first password without the mailed code: none was asked for, and the password is refused" 409 "$r"
r=$(req rigger POST "$API/user/first-password/code"); check "an account that has a password is refused the code: the rigger changes hers with the one she has" 409 "$r"
r=$(req rookie POST "$API/user/first-password/code"); check "the rookie asks for the code of a first password and is told his account has no confirmed address: the simulated provider vouched for him under his login name" 409 "$r"
assert_py "in a sentence that says what to do" "$r" "rows['message'].startswith('Your account has no confirmed email address') and 'confirm it from the link we send you' in rows['message']"
ROOKIE_LINK='mail (not sent) to rookie@fleet.example, subject "Confirm your email address for Lodestar"'
r=$(req rookie POST "$API/user/email" '{"email":"rookie@fleet.example"}'); check "he adds his address on Your account" 200 "$r"
for _ in $(seq 1 100); do grep -aq "$ROOKIE_LINK" "$LOG" && break; sleep 0.1; done
ROOKIE_TOKEN=$(grep -a -A 4 "$ROOKIE_LINK" "$LOG" | grep -ao 'verify=[A-Za-z0-9_-]*' | tail -1 | cut -d= -f2)
r=$(req rookie POST "$API/user/email/verify" "{\"token\":\"$ROOKIE_TOKEN\"}"); check "and confirms it from the link mailed to it" 200 "$r"
FIRST_CODES='subject "Your code to choose a Lodestar password is'
first_codes=$(grep -ac "$FIRST_CODES" "$LOG")
r=$(req rookie POST "$API/user/first-password/code"); check "the rookie asks again, and the code is mailed to the address he confirmed" 200 "$r"
for _ in $(seq 1 100); do [ "$(grep -ac "$FIRST_CODES" "$LOG")" -gt "$first_codes" ] && break; sleep 0.1; done
FIRST_CODE=$(grep -a "$FIRST_CODES" "$LOG" | tail -1 | sed -E 's/.*password is ([0-9]{3}) ([0-9]{3}).*/\1\2/')
r=$(req rookie POST "$API/user/first-password" "{\"code\":\"$FIRST_CODE\",\"password\":\"follow-the-lodestar-home\"}"); check "and chooses his password with it" 200 "$r"
r=$(req rookie GET "$API/user/session"); assert_py "his session stands, the one the persona provider opened: a first password ends no session" "$r" "rows['authenticated'] and rows['username']=='rookie' and rows['directory']=={'method':'oidc','connection':'persona'}"
r=$(req rookie POST "$API/user/first-password/code"); check "and his account takes no second first password" 409 "$r"
r=$(warning rookie "$MAKE_ONLY" '{}'); check "the rookie, signed in through Bastion's directory and with a password of his own, asks what turning it on would do" 200 "$r"
assert_py "the server writes the words: who will be able to enter, that an administrator of the sector who has a password still gets in, how many seated there will not, and what the button says; the count takes in the portal's members, whom a marshal does not list, so the sentence says the names are the people he may list" "$r" "(lambda m: m is not None and int(m.group(1)) > len(rows['names']) and int(m.group(2)) == len(rows['names']))(__import__('re').fullmatch(r'Only people who sign in through Persona will be able to enter this sector\. An administrator of this sector who has a password can still sign in with it and a code sent to their email\. (\d+) people seated here sign in another way and will lose access\. The (\d+) of them you may list are named here\.', rows['consequence'])) and rows['confirm']=='Admit only people who sign in through Persona'"
assert_py "and names them to him as a list of their own, since a marshal lists the sector's people, each by name and sign-in name in the order of their sign-in names: the rigger, the bosun and the pilot among them, and neither the rookie, who signed in through the directory, nor the governor, a super administrator" "$r" "(lambda users: users==sorted(users) and {'rigger','bosun','pilot'} <= set(users) and not {'rookie','governor'} & set(users))([n.split(' (')[-1].rstrip(')') for n in rows['names']])"
r=$(req rigger GET "$API/user-domains"); assert_py "asking writes nothing: the rigger still charts Bastion" "$r" "$OPEN == ['$ANVIL_ID','$BASTION_ID']"
r=$(req rookie POST "$MAKE_ONLY" '{}'); check "the rookie turns Bastion's directory only on with the sector's method: he is its marshal, signed in through its directory" 200 "$r"
r=$(req governor GET "$API/sectors/$BASTION_ID"); assert_py "and the Sectors record shows the flag" "$r" "rows['directoryOnly'] is True"
r=$(req rigger GET "$API/user-domains"); assert_py "the rigger is kept out again at once, and her chart says why" "$r" "$OPEN == ['$ANVIL_ID'] and $UNAVAILABLE == {'$BASTION_ID': '$BY_PASSWORD'}"
# A sector's own marshal keeps a way in, so a sector whose directory has a problem can be
# mended by the people who run it: the role held in Bastion itself, a password and the
# code sent to the person's email. The rigger signed in that way; made a marshal of
# Bastion, her session enters at its next request and her row in Bastion's list of its
# people says nothing, and the role taken back closes the door at her next request.
RIGGER_ID=$(account rigger)
r=$(req governor POST "$API/assign-crew-role" "{\"userId\":\"$RIGGER_ID\",\"role\":\"SectorMarshal\",\"domain\":\"$BASTION_ID\"}"); check "the governor makes the rigger a marshal of Bastion itself" 204 "$r"
r=$(req rigger GET "$API/user-domains"); assert_py "the rigger's chart lights Bastion at her next request, with nothing listed as not available: Bastion admits its own marshal by her password and the code" "$r" "$OPEN == ['$ANVIL_ID','$BASTION_ID'] and $UNAVAILABLE == {}"
r=$(req rigger GET "$API/sectors/$BASTION_ID/sign-in-settings"); assert_py "and she reads Bastion's switch, which she could turn off from the inside: it is on" "$r" "rows['directoryOnly'] is True"
r=$(req governor GET "$API/sectors/$BASTION_ID/sign-in-settings"); assert_py "the governor reads Bastion's sign-in settings, which say whether the sector vouches for its directory's second factor" "$r" "'secondFactor' in rows"
r=$(warning governor "$API/sectors/$BASTION_ID/vouch-for-sector-directory-second-factor" '{}'); check "signed in with a password, the governor is refused the warning of vouching for Bastion's directory: only a person signed in through it may say so" 409 "$r"
r=$(warning governor "$API/sectors/$DAWN_ID/vouch-for-sector-directory-second-factor" '{}'); check "and in Dawn, which has no directory, there is no directory to vouch for" 409 "$r"
r=$(req governor GET "$API/sectors/$BASTION_ID/crew-sector-users?limit=200"); assert_py "Bastion's list of its people says nothing of her now, and still says the bosun cannot enter" "$r" "[u.get('cannotEnter') for u in rows if u['username']=='rigger']==[None] and [u.get('cannotEnter') for u in rows if u['username']=='bosun']==[\"$KEPT_OUT\"]"
r=$(req governor POST "$API/remove-crew-role" "{\"userId\":\"$RIGGER_ID\",\"role\":\"SectorMarshal\",\"domain\":\"$BASTION_ID\"}"); check "the governor takes the marshal's role back from the rigger" 204 "$r"
r=$(req rigger GET "$API/user-domains"); assert_py "and the door closes at her next request, not at her next sign-in" "$r" "$OPEN == ['$ANVIL_ID'] and $UNAVAILABLE == {'$BASTION_ID': '$BY_PASSWORD'}"
r=$(req bosun GET "$API/user-domains"); assert_py "the bosun's chart goes dark: the session stands, and reaches no sector, with Bastion not available" "$r" "$OPEN == [] and $UNAVAILABLE == {'$BASTION_ID': '$BY_PASSWORD'}"
r=$(req rookie GET "$API/user-domains"); assert_py "the rookie, through Bastion's directory, enters it, and every other sector however he signed in" "$r" "$OPEN == sorted(['$ANVIL_ID','$BASTION_ID','$CINDER_ID','$DAWN_ID','$EMBER_ID']) and $UNAVAILABLE == {}"
r=$(req rookie GET "$API/sectors/$BASTION_ID/missions"); check "Bastion's missions answer him" 200 "$r"
r=$(req governor POST "$API/remove-crew-role" "{\"userId\":\"$ROOKIE_ID\",\"role\":\"SectorMarshal\",\"domain\":\"$BASTION_ID\"}"); check "the governor takes the marshal's role back from the rookie" 204 "$r"
r=$(req navigator PATCH "$API/resources" "[{\"op\":\"remove\",\"path\":\"/sectors/$ANVIL_ID/sector-directories/$ANVIL_DIRECTORY\"}]"); check "the navigator removes Anvil's directory: Anvil is not directory only, and the Workspace is free again" 200 "$r"
r=$(req navigator POST "$API/sectors/$CINDER_ID/take-sector-directory" '{}'); check "the navigator makes the fleet's Workspace Cinder's directory again, with the sector's own method" 200 "$r"
r=$(req governor GET "$API/sectors/$CINDER_ID/sector-directories"); assert_py "a row set from a sign-in names no default seat: a stranger from the fleet's directory is admitted by invitation only until one is named" "$r" "[(d['method'],d['connection'],d.get('defaultSeat')) for d in rows]==[('google','example',None)]"
CINDER_DIRECTORY=$(body "$r" | py "print(rows[0]['id'])")
# How a sector admits its directory's people is the sector's own to say, with two more
# methods: OpenSectorToDirectory names the seat, behind a warning that says who will
# enter and with what role, and MakeSectorInviteOnly clears it. The record's own update
# never writes the seat.
OPEN_CINDER="$API/sectors/$CINDER_ID/open-sector-to-directory"
r=$(req marshal POST "$OPEN_CINDER" '{"role":"SectorCrew"}'); check "Cinder does not exist for the marshal of Anvil: its method answers her as an unknown sector's" 404 "$r"
r=$(req governor PATCH "$API/resources" "[{\"op\":\"patch\",\"path\":\"/sectors/$CINDER_ID/sector-directories/$CINDER_DIRECTORY\",\"value\":{\"defaultSeat\":\"SectorCrew\"}}]"); check "the record's update does not take the default seat: it is named with the sector's method" 400 "$r"
r=$(req governor POST "$OPEN_CINDER" '{"role":"Admiral"}'); check "a role that is not one of the sector's is refused" 400 "$r"
r=$(warning governor "$OPEN_CINDER" '{"role":"SectorCrew"}'); check "the governor asks what opening Cinder to its directory with SectorCrew would do" 200 "$r"
assert_py "the server writes the words: who will enter and with what role, and what the button says" "$r" "rows['consequence']=='Anyone who signs in through example will be able to enter this sector without an invitation and gets the role Sector crew.' and rows['confirm']=='Open to people who sign in through example'"
r=$(req governor GET "$API/sectors/$CINDER_ID/sector-directories"); assert_py "asking wrote nothing: the row names no seat" "$r" "[d.get('defaultSeat') for d in rows]==[None]"
r=$(req governor POST "$OPEN_CINDER" '{"role":"SectorCrew"}'); check "the governor opens Cinder to its directory's people, each given SectorCrew" 200 "$r"
r=$(req governor GET "$API/sectors/$CINDER_ID/sector-directories"); assert_py "the row names SectorCrew" "$r" "[d.get('defaultSeat') for d in rows]==['SectorCrew']"
r=$(req governor POST "$API/sectors/$CINDER_ID/make-sector-invite-only" '{}'); check "the governor makes Cinder invite only, which is plain" 200 "$r"
r=$(req governor GET "$API/sectors/$CINDER_ID/sector-directories"); assert_py "the row names no seat: a stranger from the fleet's directory is now admitted by invitation only" "$r" "[d.get('defaultSeat') for d in rows]==[None]"
r=$(req governor POST "$OPEN_CINDER" '{"role":"SectorCrew"}'); check "and opens it with SectorCrew again" 200 "$r"
r=$(req governor GET "$API/sectors/$CINDER_ID/sector-directories"); assert_py "the row names SectorCrew" "$r" "[d.get('defaultSeat') for d in rows]==['SectorCrew']"
r=$(req governor POST "$API/remove-crew-role" "{\"userId\":\"$NAVIGATOR_ID\",\"role\":\"SuperAdministrator\"}"); check "the governor takes the Super Administrator role back from the navigator" 204 "$r"
r=$(req navigator GET "$API/user-domains"); assert_py "and Bastion is closed to the navigator again: he is no super administrator now and no marshal of Bastion's own signed in with a password, and every sector that is not directory only still admits him" "$r" "$OPEN == sorted(['$ANVIL_ID','$CINDER_ID','$DAWN_ID','$EMBER_ID']) and $UNAVAILABLE == {'$BASTION_ID': '$THROUGH_THE_FLEET'}"

# ---- squadrons config page: the array config's request ----
# The Squadrons page's "Other squadrons in this sector" is an arrayConfig over the same resource, its listFilter excluding the page's row by the indexed key; Squadrons declares a maximum, so the library asks one server page (the key column alone, with the count) and draws each row by the iterated config. Demonstrates: config.array.
r=$(req marshal GET "$ANVIL/squadrons?columns=id&filter=id:ne:$HAMMER&count=true"); check "the other squadrons in Anvil: one server page of the squadrons that are not Hammer" 200 "$r"
assert_py "the page holds Tongs alone, its key and nothing else" "$r" "[s['id'] for s in rows]==['$TONGS'] and all(set(s)=={'id'} for s in rows)"

# ---- the Hangars page: a create in a dialog, a pass held by a group ----
# The Hangars page is a list of the open sector drawn from its config, and its create opens in a dialog, as every list's does: Add a hangar opens the form over the list, the form sends its one add to the hangars' own route (Hangar is left off the consolidated patch, so the new id comes back under ids), and the list reads its rows again. A hangar's own page lists its passes, each holder by name: a pass holds its group's id, and the Group column resolves the ids on the page against the sector's groups with one in filter. The Bay keepers, a group kept in Anvil, hold the seeded pass to run the Quarantine Bay, and the sentry, who is in the group, holds no pass and flies with no squadron, has the bay through them alone. Add a pass is the page's second dialog: a pass with no holder is refused in words the dialog shows, and one given to the group picked from the sector's groups opens the new hangar to the sentry at his next request. Demonstrates: list.create-dialog, @subjectSet.on-groups.
login sentry
r=$(req sentry GET "$ANVIL/hangars"); assert_py "the sentry's hangars are the bay alone: no pass names him and he flies with no squadron, and the Bay keepers, his group, hold a pass to run it" "$r" "[h['name'] for h in rows]==['Quarantine Bay']"
r=$(req marshal PATCH "$ANVIL/hangars" '[{"op":"add","path":"/","value":{"name":"Anvil Dock Two","zone":"dock"}}]'); check "the marshal adds a hangar through the dialog: the form's one add, on the hangars' own route" 200 "$r"
DOCK_TWO=$(body "$r" | py "print(rows['ids'][0])")
r=$(req marshal GET "$ANVIL/hangars?columns=id,name,zone&count=true"); assert_py "the list reads its rows again, and the new hangar is on it in its place" "$r" "[(h['id'],h['name']) for h in rows]==[('$DOCK_ONE','Anvil Dock One'),('$DOCK_TWO','Anvil Dock Two'),('$QUARANTINE_BAY','Quarantine Bay')]"
r=$(req marshal GET "$ANVIL/hangar-passes?filter=hangarId:eq:$QUARANTINE_BAY&columns=id,userId,squadronId,groupId,levelId,expiresAt"); check "the bay's page lists the bay's passes" 200 "$r"
assert_py "one of them names a group and nobody else, at the run level" "$r" "[(p.get('userId'),p.get('squadronId'),p['levelId']) for p in rows if p.get('groupId')]==[(None,None,'run')]"
BAY_KEEPERS=$(body "$r" | py "print([p['groupId'] for p in rows if p.get('groupId')][0])")
r=$(req marshal GET "$ANVIL/crew-sector-groups?filter=id:in:($BAY_KEEPERS)&columns=id,name&limit=1"); assert_py "and the Group column draws it by name: the page's group ids resolved against the sector's groups with one in filter" "$r" "[g['name'] for g in rows]==['Bay keepers']"
r=$(req marshal GET "$ANVIL/crew-sector-groups?columns=id,name"); assert_py "the group picker on a pass offers the sector's groups, the Bay keepers among them under the id the pass holds" "$r" "any(g['id']=='$BAY_KEEPERS' and g['name']=='Bay keepers' for g in rows)"
r=$(req marshal PATCH "$API/resources" "[{\"op\":\"add\",\"path\":\"/sectors/$ANVIL_ID/hangar-passes\",\"value\":{\"hangarId\":\"$DOCK_TWO\",\"levelId\":\"visit\"}}]"); check "a pass with no holder is refused" 400 "$r"
assert_py "in words the Add a pass dialog shows as they are" "$r" "'a pass needs a holder: choose a person, a squadron or a group' in rows['message']"
r=$(req marshal PATCH "$API/resources" "[{\"op\":\"add\",\"path\":\"/sectors/$ANVIL_ID/hangar-passes\",\"value\":{\"hangarId\":\"$DOCK_TWO\",\"groupId\":\"$BAY_KEEPERS\",\"levelId\":\"visit\"}}]"); check "the marshal adds a pass through the dialog: the Bay keepers visit the new dock" 200 "$r"
r=$(req marshal GET "$ANVIL/hangar-passes?filter=hangarId:eq:$DOCK_TWO&columns=id,userId,squadronId,groupId,levelId,expiresAt"); assert_py "the new dock's page lists the pass, held by the group" "$r" "[(p.get('userId'),p.get('squadronId'),p.get('groupId'),p['levelId']) for p in rows]==[(None,None,'$BAY_KEEPERS','visit')]"
r=$(req sentry GET "$ANVIL/hangars"); assert_py "and the new dock is the sentry's at his next request, through the group" "$r" "[h['name'] for h in rows]==['Anvil Dock Two','Quarantine Bay']"
r=$(req sentry PATCH "$ANVIL/hangars" "[{\"op\":\"patch\",\"path\":\"/$DOCK_TWO\",\"value\":{\"zone\":\"apron\"}}]"); check "the sentry is refused re-zoning the new dock: the group visits it" 403 "$r"
r=$(req sentry PATCH "$ANVIL/hangars" "[{\"op\":\"patch\",\"path\":\"/$QUARANTINE_BAY\",\"value\":{\"zone\":\"quarantine\"}}]"); check "and writes the bay's zone: the group runs it" 200 "$r"

# ---- salvage hold: the nullable walk, the receipt ----
page=$(curl -s -D "$S/hold.h" -L -b "$S/supercargo.jar" -H "X-XSRF-TOKEN: $(xsrf supercargo)" "$ANVIL/consignments?limit=4")
echo "$page" | py "sys.exit(0 if all(c['releasedAt'] is not None for c in rows) and len(rows)==4 else 1)" && echo "PASS  the hold's first page, releasedAt desc: released cargo first, unreleased (NULL) last in Spanner's placement" || { echo "FAIL  hold page 1: $(echo "$page" | head -c 200)"; fails=$((fails+1)); }
next=$(grep -i '^Link:' "$S/hold.h" | sed -n 's/.*<\([^>]*\)>; rel="next".*/\1/p')
seen=$(echo "$page" | py "print(','.join(c['id'] for c in rows))")
count=4
while [ -n "$next" ]; do
  page=$(curl -s -D "$S/hold.h" -L -b "$S/supercargo.jar" -H "X-XSRF-TOKEN: $(xsrf supercargo)" "$B$next")
  count=$((count + $(echo "$page" | py "print(len(rows))")))
  seen="$seen,$(echo "$page" | py "print(','.join(c['id'] for c in rows))")"
  next=$(grep -i '^Link:' "$S/hold.h" | sed -n 's/.*<\([^>]*\)>; rel="next".*/\1/p')
done
if [ "$count" = 13 ] && [ "$(echo "$seen" | tr ',' '\n' | sort -u | wc -l)" = 13 ]; then echo "PASS  the walk crosses the NULL boundary: thirteen rows, each once"; else echo "FAIL  hold walk: $count rows, $(echo "$seen" | tr ',' '\n' | sort -u | wc -l) distinct"; fails=$((fails+1)); fi
r=$(req supercargo GET "$ANVIL/consignments?sort=releasedAt&limit=5"); assert_py "ascending puts the unreleased cargo (NULL) first in Spanner's placement, five of them on this page" "$r" "len(rows)==5 and all(c['releasedAt'] is None for c in rows)"
r=$(req supercargo POST "$ANVIL/release-consignment" "{\"consignmentId\":\"$POD_BOND\"}"); check "supercargo releases a consignment (the armed manifest read, a typed receipt)" 200 "$r"
assert_py "the receipt names the bond" "$r" "rows['bondCode']=='BND-ANV-0001' and rows['releasedAt']"
r=$(req supercargo POST "$ANVIL/release-consignment" "{\"consignmentId\":\"$POD_BOND\"}"); check "second release is the frame's uniform Forbidden" 403 "$r"
r=$(req supercargo PATCH "$API/resources" "[{\"op\":\"remove\",\"path\":\"/sectors/$ANVIL_ID/consignments/$DRONES_BOND\"}]"); check "supercargo disposes of expired bond" 200 "$r"
r=$(req supercargo PATCH "$API/resources" "[{\"op\":\"remove\",\"path\":\"/sectors/$ANVIL_ID/consignments/$BULLION_BOND\"}]"); check "live bond cannot be disposed of" 403 "$r"
r=$(req salvor GET "$API/clients"); assert_py "salvor's roster is the covered and undecided outfits (Halvard, Meridian, Bastion Relay), never Vellum's refused cover" "$r" "sorted(c['id'] for c in rows) == sorted(['$HALVARD','$MERIDIAN','$BASTION_RELAY']) and all('insured' in c for c in rows)"

# ---- call log: create-form narrowing ----
r=$(req cadet GET "$API/permission-digest?domain=$ANVIL_ID"); assert_py "cadet's digest narrows the call form to summary and severity" "$r" "'DistressCalls.summary' in rows and 'DistressCalls.callerContact' not in rows"
r=$(req cadet PATCH "$API/resources" '[{"op":"add","path":"/sectors/'"$ANVIL_ID"'/distress-calls","value":{"summary":"Debris on the approach","severity":2}}]'); check "cadet files a two-field call" 200 "$r"
r=$(req cadet GET "$ANVIL/distress-calls?limit=100"); assert_py "the cadet's call log holds her own calls alone, the seeded one and the one just filed: filedBy = subject compares the id of her account, which the seed wrote and the server stamped" "$r" "sorted(c['summary'] for c in rows)==['Debris field reported on the approach lane','Debris on the approach']"
r=$(req marshal GET "$ANVIL/distress-calls?limit=100"); assert_py "the marshal's log says who filed the new call by the id of the cadet's account, with her username beside it for the page" "$r" "[(c['filedByUserId'],c['filedByName']) for c in rows if c['summary']=='Debris on the approach']==[('$CADET_ID','cadet')]"
# The Update envelope speaks for every field the caller may write, projected or not: the marshal's grant covers the write-only transcript, which no read returns, and the envelope on a seeded call names it, so the call log's edit form draws its blank input. Demonstrates: field.write-only.
r=$(req marshal GET "$ANVIL/distress-calls/$BEACON_CALL?capabilities=Update"); assert_py "the marshal's Update envelope on a seeded call names the write-only transcript the read never returns" "$r" "'transcript' in rows['zzCapabilities']['Update'] and 'transcript' not in rows and rows['zzCapabilities']['Update']==sorted(rows['zzCapabilities']['Update'])"

# ---- droid channel ----
# The droid's first reading carries the firmware's raw frame, a type declared in the droid link's own package, which the generator writes the frame's JSON and Spanner methods into (WithTypes); the list reads the frame back as the JSON it was sent, and a reading sent without one carries null. Demonstrates: typescript.types-package.
if [ -n "$KEY" ]; then
  r=$(droid POST "$DROIDS/sectors/$ANVIL_ID/ingest-droid-reports" "{\"shipId\":\"$KINGFISHER\",\"subsystem\":\"hull\",\"reading\":0.95,\"recordedAt\":\"2026-09-04T12:00:00Z\",\"frame\":{\"fw\":\"7.2\",\"hull\":{\"strain\":0.95,\"plates\":[3,7]}}}"); check "droid posts a reading (one per call; the payload is flat) with its raw frame" 200 "$r"
  r=$(droid POST "$DROIDS/sectors/$ANVIL_ID/ingest-droid-reports" "{\"shipId\":\"$KINGFISHER\",\"subsystem\":\"reactor\",\"reading\":0.55,\"recordedAt\":\"2026-09-04T12:01:00Z\"}"); check "droid posts a second reading" 200 "$r"
  r=$(droid POST "$DROIDS/sectors/$ANVIL_ID/ingest-droid-reports" "{\"shipId\":\"$KINGFISHER\",\"reading\":0.9}"); check "a reading without a subsystem is refused by the body" 400 "$r"
  r=$(droid GET "$DROIDS/sectors/$ANVIL_ID/droid-reports"); check "droid lists its channel" 200 "$r"
  assert_py "the droid reads its raw frame back as the JSON it sent, and null for the reading sent without one" "$r" "any(x.get('frame')=={'fw':'7.2','hull':{'strain':0.95,'plates':[3,7]}} for x in rows) and any(x['subsystem']=='reactor' and x.get('frame') is None for x in rows)"
  r=$(req marshal GET "$ANVIL/droid-reports"); check "droid reports have no human route" 404 "$r"
  r=$(req hazards GET "$ANVIL/sector-hazard-boards?limit=all"); assert_py "hazard board shows the worst hull reading" "$r" "any(b['shipName']=='Kingfisher' and b['subsystem']=='hull' and b['worstReading']==0.95 for b in rows)"
  assert_py "the board carries the recent readings behind the worst, newest first" "$r" "any(b['subsystem']=='hull' and b['shipName']=='Kingfisher' and [x['value'] for x in b['recent']][0]==0.95 for b in rows)"
  r=$(req hazards GET "$ANVIL/sector-hazard-boards?columns=recent.value"); check "nothing inside the nested field is a column" 400 "$r"
  r=$(req hazards GET "$ANVIL/sector-hazard-boards?filter=shipName:eq:Kingfisher,subsystem:eq:reactor"); assert_py "the board is filtered like a table: the body takes the ship name, the handler the subsystem" "$r" "[(b['shipName'],b['subsystem']) for b in rows]==[('Kingfisher','reactor')]"
  r=$(req hazards GET "$ANVIL/sector-hazard-boards?limit=1"); assert_py "the board pages: the worst reading first, one row" "$r" "len(rows)==1 and rows[0]['worstReading']==0.95"
  r=$(droid POST "$DROIDS/sectors/$ANVIL_ID/release-consignment" "{\"consignmentId\":\"b0000000-0000-4000-8000-000000000005\"}"); check "the droid releases bond through the shared method, reading the manifest under its own grant" 200 "$r"
  assert_py "the droid's receipt" "$r" "rows['bondCode']=='BND-ANV-0005'"
  r=$(droid GET "$DROIDS/sectors/$ANVIL_ID/droid-reports?offset=2"); check "offset is refused on the droid channel too" 400 "$r"
  r=$(curl -s -X POST -H 'Content-Type: application/json' -d '{}' -w '\n%{http_code}' "$DROIDS/sectors/$ANVIL_ID/ingest-droid-reports"); check "the droid channel refuses without the key" 401 "$r"
else
  echo "SKIP  droid channel: set APP_DROIDS_API_KEY on the server and here"
fi

# ---- portal ----
r=$(req client GET "$PORTAL/user-domains"); assert_py "cleo's portal lists every sector that is not directory only, Dawn and Ember charted above among them, and lists Bastion as not available: the directory's domain role is held in every sector" "$r" "$OPEN == sorted(['$ANVIL_ID','$CINDER_ID','$DAWN_ID','$EMBER_ID']) and $UNAVAILABLE == {'$BASTION_ID': '$THROUGH_THE_FLEET'}"
r=$(req client GET "$PORTAL/sectors/$ANVIL_ID/missions?capabilities=Execute&limit=200"); check "cleo tracks Halvard's missions" 200 "$r"
assert_py "portal width excludes assignedSquadronId/notes/settlement" "$r" "rows and all('assignedSquadronId' not in m and 'settlement' not in m for m in rows)"
assert_py "Stand down lights only on her company's open, claimed, or on-hold rows" "$r" "all(('StandDownMission' in m['zzCapabilities']['Execute']) == (m['statusId'] in ('open','claimed','on_hold')) for m in rows)"
page=$(curl -s -D "$S/portal.h" -L -b "$S/client.jar" -H "X-XSRF-TOKEN: $(xsrf client)" "$PORTAL/sectors/$ANVIL_ID/missions?limit=4")
grep -qi '^Link:.*rel="next"' "$S/portal.h" && echo "PASS  the portal tracker pages with the Link header under its own prefix" || { echo "FAIL  portal paging: no Link header"; fails=$((fails+1)); }
r=$(req client POST "$PORTAL/sectors/$ANVIL_ID/stand-down-mission" "{\"missionId\":\"$QUARANTINE\"}"); check "cleo stands down her company's claimed mission" 200 "$r"
r=$(req client POST "$PORTAL/sectors/$ANVIL_ID/stand-down-mission" "{\"missionId\":\"$CORVID\"}"); check "cleo cannot stand down Meridian's mission" 403 "$r"
r=$(req client PATCH "$PORTAL/resources" '[{"op":"add","path":"/sectors/'"$ANVIL_ID"'/distress-calls","value":{"summary":"Hauler drifting","severity":4,"callerContact":"cleo@halvard.example"}}]'); check "cleo files a call with her contact" 200 "$r"
r=$(req client GET "$PORTAL/sectors/$ANVIL_ID/distress-calls?limit=100"); assert_py "cleo's portal lists her own calls alone, the seeded five and the one just filed: filedBy = subject compares the id of her account in the members auth" "$r" "len(rows)==6 and 'Hauler drifting' in [c['summary'] for c in rows] and all('filedByUserId' not in c for c in rows)"
r=$(req marshal GET "$ANVIL/distress-calls?limit=100"); assert_py "the console says a client filed it: the id of her members account, which is no crew account's, and her username beside it" "$r" "[(c['filedByUserId'],c['filedByName']) for c in rows if c['summary']=='Hauler drifting']==[('$CLIENT_ID','client')]"
r=$(req client GET "$PORTAL/sectors/$ANVIL_ID/refits"); check "refits are not a portal member" 404 "$r"
r=$(req client GET "$PORTAL/sectors/$ANVIL_ID/missions/$QUARANTINE/changes"); check "cleo reads the history of her company's mission on the portal" 200 "$r"
assert_py "the history carries her stand-down of it" "$r" "any(f['field']=='statusId' and f['new']=='stood_down' for e in rows['changes'] for f in e['fields'])"

# ---- a ship's history ----
r=$(req marshal GET "$ANVIL/ships/$KINGFISHER/changes"); check "the marshal reads the Kingfisher's history" 200 "$r"
assert_py "the hail is in it as a touch: a record that changed the update time alone" "$r" "any([f['field'] for f in e['fields']]==['updatedAt'] for e in rows['changes'])"
r=$(req cadet GET "$ANVIL/ships/$KINGFISHER/changes"); check "the cadet, who may not read the ships, may not read a ship's history" 403 "$r"

# ---- bulletin ----
r=$(req marshal POST "$API/issue-bulletin" '{"announcement":"All hands: drill at 0600"}'); check "bulletin officer issues a bulletin" 200 "$r"
r=$(req cadet POST "$API/issue-bulletin" '{"announcement":"unauthorized"}'); check "cadet refused the bulletin" 403 "$r"

# ---- impersonation: view as a person, act as a person, act as a role, the watch desk ----
# Impersonation is granted with a mask. The console declares three kinds, each with the
# grant that allows it and the widest mask that grant gives: view (ViewAsUser, reading
# only), act (ActAsUser, everything except the credential actions) and role (AssumeRole).
# A request may ask for less than its kind gives, never for more: more is refused, not
# trimmed, and nothing is started.
#
# A view-as session names the person to view as by the id of their account, which is how
# the permission store names a person, and the session library refuses a principal that
# is no id. What a person reads stays a name: the session answers the cadet's username,
# the watch desk (the list of the crew auth's impersonation records) names the actor by
# username and reads the cadet's from the account the record names by id, and a change
# written under a role is signed with the actor's username and the id of their account.
r=$(req marshal POST "$API/impersonate" '{"kind":"view","principal":"cadet","reason":"walkthrough"}'); check "a view-as session names the person by the id of their account: a username as the principal is refused" 400 "$r"
r=$(req marshal GET "$API/user/session"); assert_py "and the console is still Maren's" "$r" "rows['username']=='marshal' and not rows.get('impersonation')"
r=$(req marshal POST "$API/impersonate" "{\"kind\":\"view\",\"principal\":\"$CADET_ID\",\"reason\":\"walkthrough\",\"mask\":[\"List\",\"Read\",\"Execute\"]}"); check "a view is reading only at most: a request for more than the grant gives is refused, not trimmed" 403 "$r"
r=$(req marshal POST "$API/impersonate" "{\"kind\":\"act\",\"principal\":\"$CADET_ID\",\"reason\":\"walkthrough\"}"); check "the grant to view is not the grant to act: the marshal holds view-as alone" 403 "$r"
r=$(req marshal GET "$API/user/session"); assert_py "and neither refusal started anything" "$r" "rows['username']=='marshal' and not rows.get('impersonation')"
r=$(req marshal POST "$API/impersonate" "{\"kind\":\"view\",\"principal\":\"$CADET_ID\",\"reason\":\"walkthrough\"}"); check "marshal mints a view-as session, as the cadet's account" 200 "$r"
assert_py "and is told what the session may do" "$r" "rows['mask']=='reading only'"
MINTED=$(body "$r" | py "print(rows['sessionId'])")
r=$(req marshal GET "$API/user/session"); assert_py "the console is now Cass's" "$r" "rows['username']=='cadet' and rows['impersonation']['actor']=='marshal'"
r=$(req marshal GET "$ANVIL/missions?capabilities=Execute&limit=200"); assert_py "every edge unlit under the mask" "$r" "rows and all(not m['zzCapabilities']['Execute'] for m in rows)"
r=$(req marshal POST "$ANVIL/claim-mission" "{\"missionId\":\"$HAULER\",\"squadronId\":\"$TONGS\"}"); check "a forged write on the read-only session is stopped at the door by EnforceReadOnlyMask" 403 "$r"
r=$(req marshal POST "$API/impersonate" "{\"kind\":\"view\",\"principal\":\"$PILOT_ID\"}"); check "chaining is refused" 403 "$r"
r=$(req governor GET "$API/crew-session-impersonations?limit=200"); check "the governor's watch desk lists the sessions held as someone else" 200 "$r"
assert_py "the minted session is listed, still open, with its mask in words: the marshal by username, the cadet by the username the record keeps, beside the id of the account" "$r" "any(s['sessionId']=='$MINTED' and s['actorUsername']=='marshal' and s['principalKind']=='User' and s['principalUserId']=='$CADET_ID' and s['principalUsername']=='cadet' and s['mask']=='reading only' and not s.get('endedAt') for s in rows)"
r=$(req governor GET "$API/crew-session-users?limit=200"); assert_py "and the list of the crew's accounts answers that id as the cadet's" "$r" "any(u['id']=='$CADET_ID' and u['username']=='cadet' for u in rows)"
r=$(req cadet GET "$API/crew-session-impersonations"); check "the cadet may not operate the desk" 403 "$r"
r=$(req marshal POST "$API/impersonate/end" '{}'); assert_py "marshal returns to self" "$r" "rows['restored'] is True"
r=$(req marshal GET "$API/user/session"); assert_py "the console is Maren's again, no record" "$r" "rows['username']=='marshal' and not rows.get('impersonation')"
r=$(req marshal POST "$API/impersonate" "{\"kind\":\"view\",\"principal\":\"$CADET_ID\",\"reason\":\"to be revoked\"}"); check "marshal mints another view-as session" 200 "$r"
MINTED=$(body "$r" | py "print(rows['sessionId'])")
r=$(req cadet POST "$API/end-crew-session-impersonation" "{\"sessionId\":\"$MINTED\"}"); check "the cadet may not revoke it" 403 "$r"
r=$(req governor POST "$API/end-crew-session-impersonation" "{\"sessionId\":\"$MINTED\"}"); check "the governor revokes it from the watch desk" 204 "$r"
r=$(req marshal GET "$ANVIL/missions"); check "the revoked console's next request is refused" 401 "$r"
r=$(req governor GET "$API/crew-session-impersonations/$MINTED"); assert_py "the desk keeps the record, ended as revoked" "$r" "rows['endedAt'] and rows['endReason']=='Revoked'"
login marshal
# Act as a person: the governor holds the StandIn role, the grant to act (ActAsUser), and
# acts as the marshal. The session does what the marshal may do, except the actions
# classed credential and the actions classed access. The generator classes access the
# writes of the records that decide what a person may do (a pilot's registry row, a
# certification, a client's contact, a place in a squadron, a hangar pass, and a
# squadron's own row, which says which wing its members are in), so the mask names none
# of them to refuse it: the session cannot change how anyone signs in or who may do
# what, and its digest leaves those out, so no page offers them. The kind keeps one of
# those records out of the class, the hangar passes, which a person who stands in for an
# administrator hands out, and the mask says so in its words. An account disabled,
# enabled or deleted carries no class: that is work a person who stands in for an
# administrator does, so the session disables and enables an account as the marshal may.
#
# The refusal is shown on a person the marshal's own grant reaches, so it is the mask's
# and not her roles': her sector's credential methods stop at a person whose account the
# sector does not manage, and Anvil, which has no directory, manages no seeded person's
# (each holds a role somewhere else), so she first invites one into Anvil, who accepts
# with a password of their own and is then a person whose account Anvil manages, and runs
# the method herself, as a dry run.
r=$(req marshal GET "$API/permission-digest?domain=$ANVIL_ID"); assert_py "the marshal's own digest carries her sector's credential methods" "$r" "'Execute' in rows.get('RequireCrewSectorPasswordChange',{}) and 'Execute' in rows.get('SetCrewSectorUserEmail',{})"
r=$(req marshal POST "$ANVIL/invite-crew-sector-user" '{"email":"gus@example.com","roles":["Cadet"]}'); check "the marshal invites a person into Anvil" 200 "$r"
GUS_TOKEN=$(invitation_mailed gus@example.com "$LOG" | grep -ao 'invitation=[A-Za-z0-9_-]*' | head -1 | cut -d= -f2)
curl -s -L -c "$S/gus.jar" -b "$S/gus.jar" -o /dev/null "$API/user/session"
r=$(req gus POST "$API/user/invitation" '{"token":"'"$GUS_TOKEN"'"}'); check "the invited person follows the mailed link" 200 "$r"
r=$(req gus POST "$API/user/invitation/sign-up" '{"username":"gus","password":"orbit-and-anchor"}'); check "and signs up with a password of their own" 200 "$r"
second_factor gus "$API" gus@example.com "$LOG"
r=$(req marshal GET "$ANVIL/crew-sector-user-roles"); assert_py "Anvil's list of the roles held carries the new person, whom Anvil holds alone" "$r" "[h['role'] for h in rows if h['username']=='gus']==['Cadet']"
GUS_ID=$(body "$r" | py "print([h['userId'] for h in rows if h['username']=='gus'][0])")
r=$(dryrun marshal POST "$ANVIL/set-crew-sector-user-email" "{\"userId\":\"$GUS_ID\",\"email\":\"gus.new@example.com\"}"); check "the marshal herself may set that person's address: her dry run would commit" 200 "$r"
ACT_MASK='everything except access actions (still allowed: writing HangarPasses) and credential actions'
r=$(req governor POST "$API/impersonate" "{\"kind\":\"act\",\"principal\":\"$MARSHAL_ID\",\"reason\":\"walkthrough\"}"); check "governor mints a session that acts as the marshal" 200 "$r"
assert_py "and is told what the session may do" "$r" "rows['mask']=='$ACT_MASK'"
ACTING=$(body "$r" | py "print(rows['sessionId'])")
r=$(req governor GET "$API/user/session"); assert_py "the console is Maren's, and its record carries the mask" "$r" "rows['username']=='marshal' and rows['impersonation']['actor']=='governor' and rows['impersonation']['refusedClasses']==['access','credential'] and rows['impersonation']['maskWords']=='$ACT_MASK'"
r=$(req governor POST "$API/issue-bulletin" '{"announcement":"Relief watch: drill moved to 0700"}'); check "acting as the marshal, a write of hers lands" 200 "$r"
r=$(req governor POST "$ANVIL/set-crew-sector-user-email" "{\"userId\":\"$GUS_ID\",\"email\":\"gus.new@example.com\"}"); check "the same credential action on the same person is refused the session that acts as her: the mask refuses it, where her own roles allow it" 403 "$r"
r=$(req marshal POST "$ANVIL/set-crew-sector-user-email" "{\"userId\":\"$GUS_ID\",\"email\":\"gus.new@example.com\"}"); check "and the marshal, in a session of her own, sets the address" 200 "$r"
r=$(req governor POST "$ANVIL/assign-crew-sector-role" "{\"userId\":\"$GUS_ID\",\"role\":\"Pilot\"}"); check "an action that changes who may do what is refused the session too: the mask refuses the class access" 403 "$r"
r=$(req governor PATCH "$API/resources" "[{\"op\":\"add\",\"path\":\"/sectors/$ANVIL_ID/squadron-memberships/$TONGS/$GUS_ID\",\"value\":{}}]"); check "and so is a write of a record that decides what a person may do, a place in a squadron: the record's writes are classed access" 403 "$r"
r=$(req governor POST "$ANVIL/disable-crew-sector-user" "{\"userId\":\"$GUS_ID\"}"); check "an account disabled carries no class: the session that acts as her disables the person's account, as she may" 204 "$r"
r=$(req governor POST "$ANVIL/enable-crew-sector-user" "{\"userId\":\"$GUS_ID\"}"); check "and enables it again" 204 "$r"
r=$(req governor GET "$API/permission-digest?domain=$ANVIL_ID"); assert_py "the session's digest leaves the credential and the access methods out and keeps their neighbors, the account's switches among them" "$r" "'RequireCrewSectorPasswordChange' not in rows and 'SetCrewSectorUserEmail' not in rows and 'AssignCrewSectorRole' not in rows and 'Execute' in rows.get('SetCrewSectorUserName',{}) and 'Execute' in rows.get('DisableCrewSectorUser',{}) and 'Execute' in rows.get('EnableCrewSectorUser',{})"
r=$(req marshal GET "$API/crew-session-impersonations?limit=200"); assert_py "the watch desk says what the session may do, in words" "$r" "any(s['sessionId']=='$ACTING' and s['actorUsername']=='governor' and s['principalUserId']=='$MARSHAL_ID' and s['mask']=='$ACT_MASK' for s in rows)"
r=$(req governor POST "$API/impersonate/end" '{}'); assert_py "governor returns to self" "$r" "rows['restored'] is True"

# The act kind keeps the writes of hangar passes, so a person who stands in for the
# marshal hands out a pass. Whom a pass reaches is then held by the rule that nobody is
# the subject of what they do while they act as someone else. A pass names a person or a
# squadron, and a pass given to a squadron is given to everyone who flies with it: the
# rule asks whether the real person behind the session flies with it, by the squadron
# set's own declaration. The pilot flies with Tongs. The governor gives him the grant to
# act as a person and the grant to act as a role. Acting as the marshal he gives a pass
# to another person and to a squadron he does not fly with, and takes both back; he is
# refused a pass for himself, a pass for Tongs, and a change to the pass Tongs holds. A
# request may drop the kind's exception and may never add one. Under a role, where no
# mask stands in front, the same rule holds the row his wings are read through: he does
# not move Tongs to another wing, he renames it, and he moves a squadron he does not
# fly with.
# Demonstrates: impersonation.never-the-subject, impersonation.grant-mask.
r=$(req governor POST "$API/assign-crew-role" "$(role "$PILOT_ID" StandIn)"); check "the governor gives the pilot the grant to act as a person" 204 "$r"
r=$(req governor POST "$API/assign-crew-role" "$(role "$PILOT_ID" CommandStaff)"); check "and the grant to act as a role" 204 "$r"
login pilot
give_pass() { echo "[{\"op\":\"add\",\"path\":\"/sectors/$ANVIL_ID/hangar-passes\",\"value\":{\"hangarId\":\"$QUARANTINE_BAY\",\"$1\":\"$2\",\"levelId\":\"visit\"}}]"; } # give_pass <userId|squadronId> <id>: a visiting pass to the Quarantine Bay, as one operation of the consolidated patch
move() { echo "[{\"op\":\"patch\",\"path\":\"/sectors/$ANVIL_ID/squadrons/$1\",\"value\":{\"wingId\":\"$2\"}}]"; } # move <squadron> <wing>
TONGS_PASS=61000000-0000-4000-8000-000000000001   # the pass Tongs runs Anvil Dock One by
ACTING_AS='You are acting as someone else, so you cannot'
r=$(req pilot POST "$API/impersonate" "{\"kind\":\"act\",\"principal\":\"$MARSHAL_ID\",\"reason\":\"walkthrough\"}"); check "the pilot mints a session that acts as the marshal" 200 "$r"
assert_py "whose mask keeps the writes of hangar passes" "$r" "rows['mask']=='$ACT_MASK'"
r=$(req pilot PATCH "$API/resources" "$(give_pass userId "$CADET_ID")"); check "acting as the marshal, he gives the cadet a pass: the kind keeps the record's writes out of the class access" 200 "$r"
r=$(req pilot PATCH "$API/resources" "$(give_pass squadronId "$HAMMER")"); check "and gives one to Hammer, a squadron he does not fly with" 200 "$r"
r=$(req pilot PATCH "$API/resources" "$(give_pass userId "$PILOT_ID")"); check "a pass for his own account is refused" 403 "$r"
assert_py "he is told that he is acting as someone else" "$r" "'$ACTING_AS add your own hangar pass record.' in json.dumps(rows)"
r=$(req pilot PATCH "$API/resources" "$(give_pass squadronId "$TONGS")"); check "so is a pass for Tongs, which he flies with: a pass given to a squadron is given to its people" 403 "$r"
assert_py "for the same reason" "$r" "'$ACTING_AS add a hangar pass record for one of your own squadrons.' in json.dumps(rows)"
r=$(req pilot PATCH "$API/resources" "[{\"op\":\"patch\",\"path\":\"/sectors/$ANVIL_ID/hangar-passes/$TONGS_PASS\",\"value\":{\"levelId\":\"visit\"}}]"); check "and so is a change to the pass Tongs holds" 403 "$r"
assert_py "for the same reason" "$r" "'$ACTING_AS change a hangar pass record of one of your own squadrons.' in json.dumps(rows)"
r=$(req pilot GET "$ANVIL/hangar-passes"); assert_py "the two passes he gave are there, and the pass Tongs holds is as it was" "$r" "len([p for p in rows if p['hangarId']=='$QUARANTINE_BAY' and p['levelId']=='visit' and (p.get('userId')=='$CADET_ID' or p.get('squadronId')=='$HAMMER')])==2 and [p['levelId'] for p in rows if p['id']=='$TONGS_PASS']==['run']"
for given in $(body "$r" | py "print(' '.join(p['id'] for p in rows if p['hangarId']=='$QUARANTINE_BAY' and p['levelId']=='visit' and (p.get('userId')=='$CADET_ID' or p.get('squadronId')=='$HAMMER')))"); do
  r=$(req pilot PATCH "$API/resources" "[{\"op\":\"remove\",\"path\":\"/sectors/$ANVIL_ID/hangar-passes/$given\"}]"); check "he takes a pass he gave back: the kind keeps a removal with the other writes" 200 "$r"
done
r=$(req pilot POST "$API/impersonate/end" '{}'); assert_py "the pilot returns to self" "$r" "rows['restored'] is True"
r=$(req pilot POST "$API/impersonate" "{\"kind\":\"act\",\"principal\":\"$MARSHAL_ID\",\"reason\":\"walkthrough\",\"refuseClasses\":[\"access\"]}"); check "a request may drop the exception: it names the class access and keeps nothing out of it" 200 "$r"
assert_py "and the session's mask keeps no pass" "$r" "rows['mask']=='everything except access actions and credential actions'"
r=$(req pilot PATCH "$API/resources" "$(give_pass userId "$CADET_ID")"); check "that session is refused the cadet's pass" 403 "$r"
assert_py "by its mask, which answers before the rule is asked" "$r" "'$ACTING_AS' not in json.dumps(rows)"
r=$(req pilot POST "$API/impersonate/end" '{}'); assert_py "the pilot returns to self" "$r" "rows['restored'] is True"
r=$(req pilot POST "$API/impersonate" "{\"kind\":\"act\",\"principal\":\"$MARSHAL_ID\",\"reason\":\"walkthrough\",\"refuseClasses\":[\"access\"],\"exceptWrites\":[\"Pilots\"]}"); check "a request never adds an exception its kind does not give: it is refused, not trimmed" 403 "$r"
r=$(req pilot GET "$API/user/session"); assert_py "and nothing was started" "$r" "rows['username']=='pilot' and not rows.get('impersonation')"
r=$(req pilot POST "$API/impersonate" '{"kind":"role","principal":"SectorMarshal","reason":"walkthrough"}'); check "the pilot acts as the Sector Marshal role, a kind with no mask" 200 "$r"
r=$(req pilot GET "$API/user/session"); assert_py "the session's record names him as the actor, the person the rule asks about" "$r" "rows['impersonation']['actor']=='pilot'"
r=$(req pilot PATCH "$API/resources" "[{\"op\":\"add\",\"path\":\"/sectors/$ANVIL_ID/wings\",\"value\":{\"name\":\"Reserve Wing\"}}]"); check "he adds a wing to Anvil" 200 "$r"
r=$(req pilot GET "$ANVIL/wings")
RESERVE=$(body "$r" | py "print([w['id'] for w in rows if w['name']=='Reserve Wing'][0])")
FORGE=$(body "$r" | py "print([w['id'] for w in rows if w['name']=='Forge Wing'][0])")
r=$(req pilot PATCH "$API/resources" "$(move "$TONGS" "$RESERVE")"); check "Tongs moved to the new wing is refused: the wings he is in are read through the row of the squadron he flies with" 403 "$r"
assert_py "he is told that he is acting as someone else" "$r" "'$ACTING_AS change the wing id of the squadron record that decides your own wings.' in json.dumps(rows)"
r=$(req pilot PATCH "$API/resources" "$(give_pass squadronId "$TONGS")"); check "the pass for Tongs is refused under a role as it is under the mask" 403 "$r"
assert_py "for the same reason as before" "$r" "'$ACTING_AS add a hangar pass record for one of your own squadrons.' in json.dumps(rows)"
r=$(req pilot PATCH "$API/resources" "[{\"op\":\"patch\",\"path\":\"/sectors/$ANVIL_ID/squadrons/$TONGS\",\"value\":{\"name\":\"Tongs Reforged\"}}]"); check "Tongs renamed goes through: a change that leaves the wing alone moves nobody's standing, so the rule is not asked" 200 "$r"
r=$(req pilot PATCH "$API/resources" "[{\"op\":\"patch\",\"path\":\"/sectors/$ANVIL_ID/squadrons/$TONGS\",\"value\":{\"name\":\"Tongs\"}}]"); check "and it takes its name back" 200 "$r"
r=$(req pilot PATCH "$API/resources" "$(move "$HAMMER" "$RESERVE")"); check "Hammer, which he does not fly with, moves to the new wing" 200 "$r"
r=$(req pilot PATCH "$API/resources" "$(move "$HAMMER" "$FORGE")"); check "and back to the Forge Wing" 200 "$r"
r=$(req pilot PATCH "$API/resources" "[{\"op\":\"remove\",\"path\":\"/sectors/$ANVIL_ID/wings/$RESERVE\"}]"); check "the new wing is removed, and Anvil is as it was" 200 "$r"
r=$(req pilot POST "$API/impersonate/end" '{}'); assert_py "the pilot returns to self" "$r" "rows['restored'] is True"

# Nobody is the subject of what they do while they act as someone else. The marshal
# holds CommandStaff, the grant to act as a role, and acts as Headquarters, the role that
# gives the crew's roles and manages the accounts no sector manages. The kind is
# unmasked, so the session holds everything headquarters may do, and is refused each of
# those things on the marshal's own account: the rule is the identity library's, and
# reads the session's record, not its mask. The same act on anyone else goes through, and
# her own row is still read.
r=$(req marshal POST "$API/impersonate" '{"kind":"role","principal":"Headquarters","reason":"walkthrough"}'); check "the marshal acts as the Headquarters role" 200 "$r"
assert_py "with no mask" "$r" "rows['mask']=='everything'"
r=$(req marshal POST "$API/assign-crew-role" "{\"userId\":\"$MARSHAL_ID\",\"role\":\"StandIn\"}"); check "acting as headquarters, she is refused a role given to her own account" 403 "$r"
assert_py "and told that she is acting as someone else, so she cannot give herself a role" "$r" "rows['message']=='You are acting as someone else, so you cannot give yourself a role.'"
curl -s -L -c "$S/stranger.jar" -b "$S/stranger.jar" -o /dev/null "$API/user/session"
r=$(curl -s -w '\n%{http_code}' -c "$S/stranger.jar" -b "$S/stranger.jar" -H "X-XSRF-TOKEN: $(xsrf stranger)" -H 'Content-Type: application/json' \
  -d '{"username":"marshal","password":"not the password"}' "$API/user/password/login"); check "a wrong password for the marshal, from a browser of nobody's, is counted under her name" 401 "$r"
r=$(req marshal POST "$API/unlock-crew-sign-in" '{"name":"marshal"}'); check "nor does she unlock her own sign-in" 403 "$r"
assert_py "for the same reason" "$r" "rows['message']=='You are acting as someone else, so you cannot unlock your own sign-in.'"
r=$(req marshal PATCH "$API/resources" '[{"op":"patch","path":"/pilots/30000000-0000-4000-8000-000000000002","value":{"clearance":5}}]'); check "nor write her own row of the pilots' registry, which her clearance is read from: the record's generated write asks the same rule" 403 "$r"
assert_py "for the same reason" "$r" "'You are acting as someone else, so you cannot change your own pilot record.' in json.dumps(rows)"
r=$(dryrun marshal POST "$API/assign-crew-role" "{\"userId\":\"$CADET_ID\",\"role\":\"StandIn\"}"); check "the same role given to another person would go through: the dry run would commit" 200 "$r"
r=$(req marshal GET "$API/crew-session-users/$MARSHAL_ID"); check "her own row is still read" 200 "$r"
r=$(req marshal GET "$API/crew-session-impersonations"); assert_py "the generated list of impersonation records says each session's mask in words" "$r" "any(s['sessionId']=='$ACTING' and s['mask']=='$ACT_MASK' for s in rows) and any(s['mask']=='everything' and s['endedAt'] is None for s in rows) and any(s['mask']=='reading only' for s in rows)"
r=$(req marshal POST "$API/impersonate/end" '{}'); assert_py "the marshal returns to self" "$r" "rows['restored'] is True"
r=$(req governor POST "$API/impersonate" '{"kind":"role","principal":"Dispatcher","reason":"walkthrough"}'); check "governor assumes the Dispatcher role" 200 "$r"
r=$(req governor PATCH "$API/resources" "[{\"op\":\"patch\",\"path\":\"/sectors/$ANVIL_ID/missions/$COURIER\",\"value\":{\"deadline\":\"$(days +88)\"}}]"); check "deadline extended under the role (grant B, on hold is not terminal)" 200 "$r"
r=$(req governor PATCH "$API/resources" "[{\"op\":\"patch\",\"path\":\"/sectors/$ANVIL_ID/missions/$CORVID\",\"value\":{\"assignedSquadronId\":\"$HAMMER\"}}]"); check "assignment refused on a claimed mission: subject is Greer, not a dispatcher" 403 "$r"
r=$(req marshal GET "$ANVIL/missions/$COURIER/changes"); assert_py "the courier's history names 'governor, acting as the role Dispatcher'" "$r" "any(e['source']=='governor, acting as the role Dispatcher' for e in rows['changes'])"

# ---- the overdue flip ----
if [ "${LODESTAR_SKIP_FLIP:-}" != 1 ]; then
  echo "INFO  waiting for the Corvid deadline (bootstrap + 3 minutes) to pass for the overseer's flip..."
  for i in $(seq 1 40); do
    r=$(req overseer PATCH "$API/resources" "[{\"op\":\"patch\",\"path\":\"/sectors/$ANVIL_ID/missions/$CORVID\",\"value\":{\"assignedSquadronId\":\"$TONGS\"}}]")
    [ "${r##*$'\n'}" = 200 ] && break
    sleep 5
  done
  check "overseer reassigns the claimed mission once overdue (deadline < now flipped)" 200 "$r"
fi

# Every request of the run is behind this: no line of the server's log holds a mailed
# link's token but the mail that carried it, whichever kind of link it is and whether or
# not the walkthrough followed it.
mailed_tokens_only_in_mail "$LOG"

echo
if [ "$fails" -eq 0 ]; then echo "ALL CHECKS PASSED"; else echo "$fails CHECK(S) FAILED"; exit 1; fi
