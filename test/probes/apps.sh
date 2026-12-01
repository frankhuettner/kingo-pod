#!/bin/bash
# Probes 1 to 4 of step 4 (plan, part 4-0). Not a test: it prints what it
# finds ("R <probe> …") and goes on after a failure. Only made-up keys; the
# passwords are random and die with the runner.
set -u
cd "$(dirname "$0")"
here=$PWD

r() {
	printf 'R %s\n' "$*"
	printf -- '- %s\n' "$*" >>"${GITHUB_STEP_SUMMARY:-/dev/null}"
}
rnd() { openssl rand -hex 16; }
# py <code>: a short python program over stdin, for JSON
py() { python3 -c "$1"; }
code() { curl -s -o /dev/null -w '%{http_code}' "$@"; }

c=kingo-probe
work=$(mktemp -d)
ffa="$work/files-for-apps"
mkdir -p "$ffa"
PGPW=$(rnd) N8NPW=$(rnd) LFPW=$(rnd) STPW=$(rnd) AGPW=$(rnd)
N8N_ENC=$(rnd)
# Langflow wants a Fernet key: 32 bytes, url-safe base64 (round 1: "Fernet key must be 32 url-safe base64-encoded bytes")
LF_SECRET=$(python3 -c 'import base64,os; print(base64.urlsafe_b64encode(os.urandom(32)).decode())')
OWNERPW="K$(rnd)9"
PG_IMG=docker.io/pgvector/pgvector:pg16-trixie
N8N_IMG=docker.io/n8nio/n8n:2.47.7
LF_IMG=docker.io/langflowai/langflow:1.13.2
# the ports of abp-fmba-2027 (+2028)
PGP=7460 N8NP=7706 LFP=9888
N8N=http://127.0.0.1:$N8NP
LF=http://127.0.0.1:$LFP
OR_FAKE="sk-or-v1-$(printf '%064d' 0)"
AN_FAKE="sk-ant-api03-$(printf '%086d' 0)"

r "0 podman $(podman --version | cut -d' ' -f3) · network $(podman info --format '{{.Host.NetworkBackend}}') · rootless $(podman info --format '{{.Host.Security.Rootless}}') · cgroups $(podman info --format '{{.Host.CgroupManager}}') · podman.socket $(systemctl --user is-active podman.socket 2>&1 | head -1)"

# wait <seconds> <command…>: until the command succeeds; prints the seconds
wait_for() {
	local limit=$1 s
	shift
	s=$(date +%s)
	until "$@" >/dev/null 2>&1; do
		[ $(($(date +%s) - s)) -ge "$limit" ] && {
			echo "timeout"
			return 1
		}
		sleep 1
	done
	echo "$(($(date +%s) - s))s"
}

### Probe 1: Podman without Compose and without its socket

for img in $PG_IMG $N8N_IMG $LF_IMG; do
	s=$(date +%s)
	podman pull -q "$img" >/dev/null 2>"$work/pull.err"
	e=$?
	idx=$(skopeo inspect --raw "docker://$img" 2>/dev/null | sha256sum | cut -d' ' -f1)
	size=$(podman image inspect --format '{{.Size}}' "$img" 2>/dev/null)
	r "1 pull $img: exit $e, $(($(date +%s) - s)) s, $((${size:-0} / 1000000)) MB, index sha256:$idx"
	[ $e = 0 ] || r "1 pull error: $(tail -c 300 "$work/pull.err")"
done

podman network create $c >/dev/null 2>"$work/net.err" && r "1 network $c: dns $(podman network inspect $c --format '{{.DNSEnabled}}')" || r "1 network: $(cat "$work/net.err")"

s=$(date +%s)
podman run -d --name $c-postgres --network $c -p 127.0.0.1:$PGP:5432 \
	-e POSTGRES_USER=kingo -e POSTGRES_PASSWORD="$PGPW" -e POSTGRES_DB=postgres \
	-v $c-postgres:/var/lib/postgresql/data $PG_IMG >/dev/null
r "1 postgres ready after $(wait_for 120 podman exec $c-postgres pg_isready -U kingo -h 127.0.0.1)"

### Probe 4: roles (set up here, checked below)

podman exec -i $c-postgres psql -U kingo -d postgres -v ON_ERROR_STOP=1 -q <<SQL
CREATE ROLE n8n LOGIN PASSWORD '$N8NPW';
CREATE ROLE langflow LOGIN PASSWORD '$LFPW';
CREATE ROLE student LOGIN PASSWORD '$STPW';
CREATE ROLE agent LOGIN PASSWORD '$AGPW';
CREATE DATABASE n8n OWNER n8n;
CREATE DATABASE langflow OWNER langflow;
CREATE DATABASE classroom;
REVOKE CONNECT ON DATABASE n8n, langflow, postgres FROM PUBLIC;
\c classroom
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
CREATE SCHEMA project AUTHORIZATION agent;
GRANT USAGE ON SCHEMA public TO student, agent;
ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT SELECT ON TABLES TO agent;
ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO student;
CREATE TABLE public.sales (id int, amount numeric);
INSERT INTO public.sales VALUES (1, 10), (2, 20);
SQL
r "4 roles and databases: exit $?"

sql_as() { # sql_as <user> <password> <db> <sql>
	podman exec -e PGPASSWORD="$2" $c-postgres psql -h 127.0.0.1 -U "$1" -d "$3" -v ON_ERROR_STOP=1 -qAtc "$4" 2>&1 | tail -1
}
r "4 agent reads classroom: $(sql_as agent "$AGPW" classroom 'SELECT count(*) FROM public.sales')"
r "4 agent builds in project: $(sql_as agent "$AGPW" classroom 'CREATE TABLE project.mine (x int); SELECT 1')"
r "4 agent builds in public (should fail): $(sql_as agent "$AGPW" classroom 'CREATE TABLE public.mine (x int); SELECT 1')"
r "4 agent changes course data (should fail): $(sql_as agent "$AGPW" classroom 'DELETE FROM public.sales; SELECT 1')"
r "4 agent into n8n (should fail): $(sql_as agent "$AGPW" n8n 'SELECT 1')"
r "4 agent into langflow (should fail): $(sql_as agent "$AGPW" langflow 'SELECT 1')"
r "4 student writes classroom: $(sql_as student "$STPW" classroom 'INSERT INTO public.sales VALUES (3, 30); SELECT count(*) FROM public.sales')"
r "4 student into n8n (should fail): $(sql_as student "$STPW" n8n 'SELECT 1')"

### Probe 2: n8n without its pages

keepid=()
[ "$(podman info --format '{{.Host.Security.Rootless}}')" = true ] && keepid=(--userns keep-id:uid=1000,gid=1000)
s=$(date +%s)
podman run -d --name $c-n8n --network $c -p 127.0.0.1:$N8NP:5678 "${keepid[@]}" \
	-e DB_TYPE=postgresdb -e DB_POSTGRESDB_HOST=$c-postgres -e DB_POSTGRESDB_PORT=5432 \
	-e DB_POSTGRESDB_DATABASE=n8n -e DB_POSTGRESDB_USER=n8n -e DB_POSTGRESDB_PASSWORD="$N8NPW" \
	-e N8N_ENCRYPTION_KEY="$N8N_ENC" -e N8N_SECURE_COOKIE=false -e N8N_DIAGNOSTICS_ENABLED=false \
	-e N8N_VERSION_NOTIFICATIONS_ENABLED=false -e N8N_PERSONALIZATION_ENABLED=false \
	-e N8N_RUNNERS_ENABLED=true -e N8N_RESTRICT_FILE_ACCESS_TO=/files-for-apps \
	-v $c-n8n:/home/node/.n8n -v "$ffa:/files-for-apps" $N8N_IMG >/dev/null
n8n_up() { [ "$(code $N8N/healthz/readiness)" = 200 ]; }
r "1 n8n ready after $(wait_for 300 n8n_up) (keep-id: ${keepid[*]:-none})"
[ "$(code $N8N/healthz/readiness)" = 200 ] || r "1 n8n log: $(podman logs --tail 15 $c-n8n 2>&1 | tr '\n' ' ' | tail -c 800)"

B=(-H 'browser-id: kingo-probe' -H 'Content-Type: application/json')
jar="$work/n8n.jar"
r "2 settings: showSetupOnFirstLoad=$(curl -s "${B[@]}" $N8N/rest/settings | py 'import sys,json; print(json.load(sys.stdin)["data"]["userManagement"].get("showSetupOnFirstLoad"))' 2>&1)"
out=$(curl -s -w '\n%{http_code}' -c "$jar" "${B[@]}" -X POST $N8N/rest/owner/setup \
	-d "{\"email\":\"student@kingo.local\",\"firstName\":\"kingo\",\"lastName\":\"student\",\"password\":\"$OWNERPW\"}")
r "2 owner setup: http $(tail -1 <<<"$out") · $(head -1 <<<"$out" | head -c 300)"
login() { # login <password>
	curl -s -o /dev/null -w '%{http_code}' -c "$jar" "${B[@]}" -X POST $N8N/rest/login \
		-d "{\"emailOrLdapLoginId\":\"student@kingo.local\",\"password\":\"$1\"}"
}
r "2 login: http $(login "$OWNERPW")"

scopes=$(curl -s -b "$jar" "${B[@]}" $N8N/rest/api-keys/scopes)
r "2 scopes: $(py 'import sys,json; d=json.load(sys.stdin); d=d.get("data",d); print(len(d), " ".join(d))' <<<"$scopes" 2>&1 | head -c 1500)"
mkkey() { # mkkey <label> <python filter over the scope list>
	local list
	list=$(py "import sys,json; d=json.load(sys.stdin); d=d.get('data',d); print(json.dumps([s for s in d if $2]))" <<<"$scopes")
	curl -s -b "$jar" "${B[@]}" -X POST $N8N/rest/api-keys -d "{\"label\":\"$1\",\"expiresAt\":null,\"scopes\":$list}"
}
full=$(mkkey kingo True)
r "2 key for kingo, fields: $(py 'import sys,json; d=json.load(sys.stdin); d=d.get("data",d); print(sorted(d))' <<<"$full" 2>&1 | head -c 300)"
KEY=$(py 'import sys,json; d=json.load(sys.stdin); d=d.get("data",d); print(d.get("rawApiKey") or d.get("apiKey") or "")' <<<"$full" 2>/dev/null)
allow='(s.split(":")[0] in ("workflow","execution","dataTable","folder","tag") and s.split(":")[1] not in ("delete","move","transfer")) or s in ("credential:list","credential:read")'
agentk=$(mkkey agent "$allow")
AKEY=$(py 'import sys,json; d=json.load(sys.stdin); d=d.get("data",d); print(d.get("rawApiKey") or d.get("apiKey") or "")' <<<"$agentk" 2>/dev/null)
r "2 key for the agent: $( [ -n "$AKEY" ] && echo made || echo "not made: $(head -c 300 <<<"$agentk")") · scopes $(py "import sys,json; d=json.load(sys.stdin); d=d.get('data',d); print(' '.join(s for s in d if $allow))" <<<"$scopes")"

K=(-H "X-N8N-API-KEY: $KEY" -H 'Content-Type: application/json')
A=(-H "X-N8N-API-KEY: $AKEY" -H 'Content-Type: application/json')
for t in openRouterApi anthropicApi postgres httpHeaderAuth; do
	r "2 schema $t: $(curl -s "${K[@]}" $N8N/api/v1/credentials/schema/$t | py 'import sys,json; d=json.load(sys.stdin); print("required", d.get("required"), "props", sorted(d.get("properties",{})))' 2>&1 | head -c 400)"
done
cred() { # cred <name> <type> <data json>
	curl -s -w '\n%{http_code}' "${K[@]}" -X POST $N8N/api/v1/credentials -d "{\"name\":\"$1\",\"type\":\"$2\",\"data\":$3}"
}
o=$(cred openrouter openRouterApi "{\"apiKey\":\"$OR_FAKE\"}")
r "2 credential openrouter: http $(tail -1 <<<"$o") $(head -1 <<<"$o" | head -c 200 | sed "s/$OR_FAKE/<key>/g")"
o=$(cred anthropic anthropicApi "{\"apiKey\":\"$AN_FAKE\"}")
r "2 credential anthropic: http $(tail -1 <<<"$o") $(head -1 <<<"$o" | head -c 200 | sed "s/$AN_FAKE/<key>/g")"
o=$(cred classroom postgres "{\"host\":\"$c-postgres\",\"port\":5432,\"database\":\"classroom\",\"user\":\"student\",\"password\":\"$STPW\",\"ssl\":\"disable\",\"allowUnauthorizedCerts\":false,\"sshTunnel\":false}")
PGCRED=$(head -1 <<<"$o" | py 'import sys,json; print(json.load(sys.stdin).get("id",""))' 2>/dev/null)
r "2 credential classroom (postgres): http $(tail -1 <<<"$o") $(head -1 <<<"$o" | head -c 300 | sed "s/$STPW/<pw>/g")"
o=$(curl -s -w '\n%{http_code}' -b "$jar" "${B[@]}" -X POST $N8N/rest/credentials/test \
	-d "{\"credentials\":{\"id\":\"$PGCRED\",\"name\":\"classroom\",\"type\":\"postgres\",\"data\":{\"host\":\"$c-postgres\",\"port\":5432,\"database\":\"classroom\",\"user\":\"student\",\"password\":\"$STPW\",\"ssl\":\"disable\"}}}")
r "2 test of classroom: http $(tail -1 <<<"$o") $(head -1 <<<"$o" | head -c 300 | sed "s/$STPW/<pw>/g")"
r "2 agent key: list workflows http $(code "${A[@]}" $N8N/api/v1/workflows) · list credentials http $(code "${A[@]}" $N8N/api/v1/credentials) · make a credential (should be 403) http $(code "${A[@]}" -X POST $N8N/api/v1/credentials -d "{\"name\":\"x\",\"type\":\"openRouterApi\",\"data\":{\"apiKey\":\"$OR_FAKE\"}}")"
r "2 agent key: read a credential's secret: $(curl -s "${A[@]}" $N8N/api/v1/credentials | grep -c -- "$OR_FAKE") matches of the key"

cat >"$ffa/wf.json" <<'JSON'
{"id":"kingoProbeWf0001","name":"kingo probe","nodes":[{"parameters":{},"id":"5d1a7f0e-1b2c-4d3e-8f90-a1b2c3d4e5f6","name":"Start","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0]}],"connections":{},"settings":{},"active":false}
JSON
r "2 import:workflow: $(podman exec $c-n8n n8n import:workflow --input=/files-for-apps/wf.json 2>&1 | tail -1 | head -c 200)"
r "2 the id stays: GET /workflows/kingoProbeWf0001 http $(code "${K[@]}" $N8N/api/v1/workflows/kingoProbeWf0001)"
r "2 export:workflow --backup: $(podman exec $c-n8n n8n export:workflow --backup --output=/files-for-apps/n8n-export/ 2>&1 | tail -1 | head -c 200) · files $(ls "$ffa/n8n-export" 2>/dev/null | wc -l)"
OWNERPW1="K$(rnd)7"
r "2 change the password as the owner: http $(curl -s -o /dev/null -w '%{http_code}' -b "$jar" "${B[@]}" -X PATCH $N8N/rest/me/password -d "{\"currentPassword\":\"$OWNERPW\",\"newPassword\":\"$OWNERPW1\"}") · log in with the new one: http $(login "$OWNERPW1") · with the old one: http $(login "$OWNERPW")"
r "2 agent key deletes a workflow (should be 403): http $(code "${A[@]}" -X DELETE $N8N/api/v1/workflows/kingoProbeWf0001)"

# a credential that n8n sends only to one domain: does the HTTP node keep to it?
domcred() { # domcred <name> <extra data fields>
	curl -s "${K[@]}" -X POST $N8N/api/v1/credentials -d "{\"name\":\"$1\",\"type\":\"openRouterApi\",\"data\":{\"apiKey\":\"$OR_FAKE\"$2}}" | py 'import sys,json; d=json.load(sys.stdin); print(d.get("id") or d)'
}
r "2 schema openRouterApi allowedHttpRequestDomains: $(curl -s "${K[@]}" $N8N/api/v1/credentials/schema/openRouterApi | py 'import sys,json; d=json.load(sys.stdin); p=d.get("properties",{}); print({k:p.get(k) for k in ("allowedHttpRequestDomains","allowedDomains")}, "allOf" in d, json.dumps(d.get("allOf",""))[:300])' 2>&1 | head -c 700)"
only=$(domcred or-only ',"allowedHttpRequestDomains":"domains","allowedDomains":"openrouter.ai"')
any=$(domcred or-any '')
r "2 credentials for the domain test: only=$only any=$any"
hook() { # hook <credential id> <path>: a webhook workflow whose HTTP node uses the credential towards 127.0.0.1:9
	local wf id
	wf=$(cat <<JSON
{"name":"probe $2","settings":{},"connections":{"Hook":{"main":[[{"node":"Call","type":"main","index":0}]]}},
 "nodes":[{"parameters":{"path":"$2","responseMode":"lastNode","options":{}},"id":"0a1b2c3d-0000-4000-8000-00000000000$3","name":"Hook","type":"n8n-nodes-base.webhook","typeVersion":2,"position":[0,0],"webhookId":"0a1b2c3d-1111-4000-8000-00000000000$3"},
          {"parameters":{"url":"http://127.0.0.1:9/","authentication":"predefinedCredentialType","nodeCredentialType":"openRouterApi","options":{}},"id":"0a1b2c3d-2222-4000-8000-00000000000$3","name":"Call","type":"n8n-nodes-base.httpRequest","typeVersion":4.2,"position":[200,0],"credentials":{"openRouterApi":{"id":"$1","name":"x"}}}]}
JSON
)
	id=$(curl -s "${K[@]}" -X POST $N8N/api/v1/workflows -d "$wf" | py 'import sys,json; d=json.load(sys.stdin); print(d.get("id") or d)')
	echo "workflow $id · activate http $(code "${K[@]}" -X POST $N8N/api/v1/workflows/$id/activate) · webhook: $(sleep 1; curl -s -m 20 $N8N/webhook/$2 | head -c 300)"
}
r "2 HTTP node with the credential limited to openrouter.ai, towards 127.0.0.1: $(hook "$only" kingo-only 1)"
r "2 HTTP node with the unlimited credential, towards 127.0.0.1: $(hook "$any" kingo-any 2)"
sleep 2
# what each run said (round 2 saw only "Error in workflow" for both)
for wfn in "probe kingo-only" "probe kingo-any"; do
	wid=$(curl -s "${K[@]}" "$N8N/api/v1/workflows?limit=50" | py "import sys,json; print(next((w['id'] for w in json.load(sys.stdin)['data'] if w['name']=='$wfn'),''))")
	r "2 run of '$wfn': $(curl -s "${K[@]}" "$N8N/api/v1/executions?workflowId=$wid&includeData=true&limit=1" | py 'import sys,json
d=json.load(sys.stdin)["data"]
e=d[0] if d else {}
rd=(e.get("data") or {}).get("resultData") or {}
err=rd.get("error") or {}
print(e.get("status"), "·", err.get("message"), "·", str(err.get("description"))[:200])' 2>&1 | head -c 500)"
done

# another way to reset the login: a new bcrypt hash straight into n8n's table
python3 -m pip install --quiet --user bcrypt >/dev/null 2>&1
OWNERPW3="K$(rnd)6"
hash=$(python3 -c "import bcrypt,sys; print(bcrypt.hashpw(sys.argv[1].encode(), bcrypt.gensalt(10, prefix=b'2a')).decode())" "$OWNERPW3")
r "2 n8n's user table: $(podman exec $c-postgres psql -U kingo -d n8n -qAtc "SELECT column_name FROM information_schema.columns WHERE table_name='user' ORDER BY 1" 2>&1 | tr '\n' ' ' | head -c 400)"
r "2 new password by the database: $(podman exec $c-postgres psql -U kingo -d n8n -qAtc "UPDATE \"user\" SET password='$hash' WHERE email='student@kingo.local'" 2>&1) · log in with it: http $(login "$OWNERPW3") · the old one: http $(login "$OWNERPW1")"

r "2 user-management:reset: $(podman exec $c-n8n n8n user-management:reset 2>&1 | tail -1 | head -c 200)"
podman restart $c-n8n >/dev/null
r "2 after the reset: n8n ready after $(wait_for 120 n8n_up) · old key http $(code "${K[@]}" $N8N/api/v1/workflows) · showSetupOnFirstLoad=$(curl -s "${B[@]}" $N8N/rest/settings | py 'import sys,json; print(json.load(sys.stdin)["data"]["userManagement"].get("showSetupOnFirstLoad"))' 2>&1)"
OWNERPW2="K$(rnd)8"
r "2 settings after the reset: $(curl -s "${B[@]}" $N8N/rest/settings | py 'import sys,json; print(json.load(sys.stdin)["data"]["userManagement"])' 2>&1 | head -c 400)"
o=$(curl -s -w '\n%{http_code}' -c "$jar" "${B[@]}" -X POST $N8N/rest/owner/setup -d "{\"email\":\"student@kingo.local\",\"firstName\":\"kingo\",\"lastName\":\"student\",\"password\":\"$OWNERPW2\"}")
r "2 owner setup again: http $(tail -1 <<<"$o") · $(head -1 <<<"$o" | head -c 300) · workflow still there http $(code "${K[@]}" $N8N/api/v1/workflows/kingoProbeWf0001)"
r "2 log in after the reset: old password http $(login "$OWNERPW1") · new http $(login "$OWNERPW2")"

### Probe 3: Langflow, the official image

s=$(date +%s)
podman run -d --name $c-langflow --network $c -p 127.0.0.1:$LFP:7860 "${keepid[@]}" \
	-e LANGFLOW_DATABASE_URL="postgresql://langflow:$LFPW@$c-postgres:5432/langflow" \
	-e LANGFLOW_AUTO_LOGIN=true -e LANGFLOW_SECRET_KEY="$LF_SECRET" -e LANGFLOW_CONFIG_DIR=/app/data \
	-e LANGFLOW_HOST=0.0.0.0 -e LANGFLOW_PORT=7860 -e DO_NOT_TRACK=true \
	-v $c-langflow:/app/data -v "$ffa:/files-for-apps" $LF_IMG >/dev/null
lf_up() { [ "$(code $LF/health)" = 200 ]; }
r "1 langflow ready after $(wait_for 600 lf_up) (keep-id: ${keepid[*]:-none}) · user $(podman exec $c-langflow id -u 2>&1)"
[ "$(code $LF/health)" = 200 ] || r "1 langflow log: $(podman logs --tail 15 $c-langflow 2>&1 | tr '\n' ' ' | tail -c 800)"

tok=$(curl -s $LF/api/v1/auto_login | py 'import sys,json; print(json.load(sys.stdin).get("access_token",""))' 2>/dev/null)
r "3 auto_login: token $([ -n "$tok" ] && echo yes || echo no)"
lk=$(curl -s -H "Authorization: Bearer $tok" -H 'Content-Type: application/json' -X POST $LF/api/v1/api_key/ -d '{"name":"kingo"}')
LKEY=$(py 'import sys,json; print(json.load(sys.stdin).get("api_key",""))' <<<"$lk" 2>/dev/null)
r "3 api key: $([ -n "$LKEY" ] && echo made || echo "not made: $(head -c 200 <<<"$lk")") · without a key, list flows http $(code $LF/api/v1/flows/) · with it http $(code -H "x-api-key: $LKEY" $LF/api/v1/flows/)"
L=(-H "x-api-key: $LKEY" -H 'Content-Type: application/json')
o=$(curl -s -w '\n%{http_code}' "${L[@]}" -X POST $LF/api/v1/variables/ -d "{\"name\":\"openrouter\",\"value\":\"$OR_FAKE\",\"type\":\"Credential\",\"default_fields\":[]}")
r "3 global variable openrouter (Credential): http $(tail -1 <<<"$o")"
r "3 its value through the API: $(curl -s "${L[@]}" $LF/api/v1/variables/ | grep -c -- "$OR_FAKE") matches of the key in GET /variables/"
fid=5e0c1f6a-3b7d-4c2e-9a10-0b1c2d3e4f50
o=$(curl -s -w '\n%{http_code}' "${L[@]}" -X POST $LF/api/v1/flows/ -d "{\"id\":\"$fid\",\"name\":\"kingo probe\",\"description\":\"probe\",\"data\":{\"nodes\":[],\"edges\":[]}}")
r "3 POST /flows/ with an id: http $(tail -1 <<<"$o") · id kept: $(head -1 <<<"$o" | py "import sys,json; print(json.load(sys.stdin).get('id')=='$fid')" 2>&1)"
fid2=6f1d2a7b-4c8e-4d3f-8b21-1c2d3e4f5a61
printf '{"id":"%s","name":"kingo probe 2","description":"probe","data":{"nodes":[],"edges":[]}}' "$fid2" >"$work/flow.json"
o=$(curl -s -w '\n%{http_code}' -H "x-api-key: $LKEY" -X POST $LF/api/v1/flows/upload/ -F "file=@$work/flow.json;type=application/json")
r "3 POST /flows/upload/ with an id: http $(tail -1 <<<"$o") · ids $(head -1 <<<"$o" | py 'import sys,json; d=json.load(sys.stdin); d=d if isinstance(d,list) else [d]; print([f.get("id") for f in d])' 2>&1 | head -c 200) (wanted $fid2)"
r "3 langflow tables in its own database: $(sql_as langflow "$LFPW" langflow "SELECT count(*) FROM pg_tables WHERE schemaname='public' AND tableowner='langflow'")"

### files-for-apps: who owns what the apps write

podman exec $c-n8n sh -c 'echo n8n > /files-for-apps/from-n8n.txt' 2>"$work/w.err" || r "1 n8n write: $(cat "$work/w.err")"
podman exec $c-langflow sh -c 'echo langflow > /files-for-apps/from-langflow.txt' 2>"$work/w.err" || r "1 langflow write: $(cat "$work/w.err")"
for f in from-n8n.txt from-langflow.txt; do
	r "1 $f owned by uid $(stat -c %u "$ffa/$f" 2>&1) (you: $(id -u)) · you can delete it: $(rm "$ffa/$f" 2>&1 && echo yes)"
done

### Healthchecks without kingo asking

podman run -d --name $c-hc --health-cmd true --health-interval 2s docker.io/library/alpine:3 sleep 120 >/dev/null 2>&1
sleep 10
r "1 podman's own healthcheck after 10 s: $(podman inspect --format '{{.State.Health.Status}}' $c-hc 2>&1) · run by hand: $(podman healthcheck run $c-hc 2>&1 && echo ok)"

r "1 disk: $(podman system df 2>&1 | tr -s ' ' | tr '\n' ';' | head -c 400)"
r "1 memory: $(podman stats --no-stream --format '{{.Name}} {{.MemUsage}}' 2>&1 | tr '\n' ';')"
exit 0
