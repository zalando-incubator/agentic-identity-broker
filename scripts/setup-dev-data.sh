#!/bin/bash
# Combined setup script: Register mock OAuth2 service AND seed sample data
# Creates sample agents, services, capabilities and permission sets for the consent UI

set -e

# Allow override via environment variables for container support
ADMIN_API="${ADMIN_API:-http://localhost:14000/api}"
BROKER_HEALTH_URL="${BROKER_HEALTH_URL:-http://localhost:14000/health}"
# Separate token and authorize endpoints to support service names in Docker Compose
MOCK_SERVER_TOKEN_URL="${MOCK_SERVER_TOKEN_URL:-http://localhost:9000}"
MOCK_SERVER_AUTHORIZE_URL="${MOCK_SERVER_AUTHORIZE_URL:-http://localhost:9000}"
# CIMD mock server hostname (container DNS name in Docker Compose, localhost otherwise)
CIMD_SERVER_HOST="${CIMD_SERVER_HOST:-cimd-mock}"

RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
NC='\033[0m' # No Color

echo "========================================="
echo "Setting Up Development Environment"
echo "========================================="
echo ""

# Check if admin API is accessible
echo -n "Checking admin API connectivity... "
if curl -s -f "${BROKER_HEALTH_URL}" >/dev/null; then
	echo -e "${GREEN}OK${NC}"
else
	echo -e "${RED}FAILED${NC}"
	echo "Error: Admin API is not accessible at ${ADMIN_API}"
	echo "Please ensure the identity broker is running with admin API on port 14000"
	exit 1
fi
echo ""

# Helper: look up entity ID from a list endpoint by matching a field value.
# Uses jq when available (Docker container), falls back to grep for host environments.
# Usage: lookup_id_by_field <endpoint> <field> <value>
# Example: lookup_id_by_field "services" "client_id" "weather-api-client"
lookup_id_by_field() {
	local endpoint="$1"
	local field="$2"
	local value="$3"
	local response found
	response=$(curl -s -f "${ADMIN_API}/${endpoint}") || {
		echo -e "${RED}✗ Failed to fetch ${ADMIN_API}/${endpoint}${NC}" >&2
		return 1
	}
	if command -v jq >/dev/null 2>&1; then
		found=$(printf '%s' "$response" | jq -r --arg f "$field" --arg v "$value" '(if type == "array" then . else (.items // []) end)[] | select(.[$f] == $v) | .id' | head -1)
	else
		# Fallback: requires python3 (host environments)
		found=$(printf '%s' "$response" | python3 -c '
import sys, json
field, value = sys.argv[1], sys.argv[2]
data = json.load(sys.stdin)
items = data if isinstance(data, list) else data.get("items", [])
for item in items:
    if isinstance(item, dict) and item.get(field) == value:
        print(item["id"])
        sys.exit(0)
sys.exit(1)
' "$field" "$value" || true)
	fi
	if [ -z "$found" ] || [ "$found" = "null" ]; then
		echo -e "${RED}✗ Could not resolve existing ${endpoint} record with ${field}=${value}${NC}" >&2
		return 1
	fi
	printf '%s\n' "$found"
}


# Helper: create a capability group unless one with the canonical ID already exists.
# Capability canonical IDs are globally unique, so a rerun must not post the group again.
# Usage: ensure_capability_group <group-canonical-id> <label> <json-body>
ensure_capability_group() {
	local canonical_id="$1"
	local label="$2"
	local body="$3"
	local existing
	existing=$(curl -s -o /dev/null -w "%{http_code}" "${ADMIN_API}/capability-groups/${canonical_id}")
	if [ "$existing" = "200" ]; then
		echo -e "${YELLOW}✓ '${label}' capability group already exists${NC}"
		return 0
	fi
	local response
	response=$(curl -s -X POST "${ADMIN_API}/capability-groups" \
		-H "Content-Type: application/json" \
		-w "\n%{http_code}" \
		-d "$body")
	local http_code
	http_code=$(echo "$response" | tail -n1)
	if [ "$http_code" = "201" ]; then
		echo -e "${GREEN}✓ '${label}' capability group created${NC}"
	else
		echo -e "${RED}✗ Failed to create '${label}' capability group (HTTP $http_code)${NC}"
		echo "  Response: $(echo "$response" | sed '$d')"
		return 1
	fi
}

ensure_local_research_data() {
	ensure_capability_group "compose-local-research" "Local Research" "{
    \"canonical_id\": \"compose-local-research\",
    \"name\": \"Local Research\",
    \"description\": \"Mock provider data access for the local client\",
    \"capabilities\": [
      {
        \"canonical_id\": \"compose-local-research-read\",
        \"name\": \"Read research data\",
        \"description\": \"Read data from the mock provider\",
        \"read_only\": true,
        \"service_scopes\": [{\"service_id\": \"${MOCK_SERVICE_ID}\", \"scopes\": [\"read\"]}]
      },
      {
        \"canonical_id\": \"compose-local-research-write\",
        \"name\": \"Write research data\",
        \"description\": \"Change data at the mock provider\",
        \"read_only\": false,
        \"service_scopes\": [{\"service_id\": \"${MOCK_SERVICE_ID}\", \"scopes\": [\"write\"]}]
      }
    ]
  }"

	local response code body
	response=$(curl -s -X POST "${ADMIN_API}/permission-sets" \
		-H "Content-Type: application/json" -w "\n%{http_code}" -d '{
    "canonical_id": "compose-local-research-data",
    "name": "Research Data",
    "description": "Read and optionally change data at the mock provider",
    "capabilities": [
      {"capability_id": "compose-local-research-read", "requirement_type": "optional"},
      {"capability_id": "compose-local-research-write", "requirement_type": "optional"}
    ]
  }')
	code=$(echo "$response" | tail -n1)
	body=$(echo "$response" | sed '$d')
	if [ "$code" = "201" ]; then
		PS_RESEARCH_ID=$(printf '%s' "$body" | grep -o '"id":"[^"]*"' | head -1 | cut -d'"' -f4)
		echo -e "${GREEN}✓ 'Research Data' permission set created (ID: $PS_RESEARCH_ID)${NC}"
	elif [ "$code" = "409" ]; then
		PS_RESEARCH_ID=$(lookup_id_by_field "permission-sets" "canonical_id" "compose-local-research-data")
		echo -e "${YELLOW}✓ 'Research Data' permission set already exists (ID: $PS_RESEARCH_ID)${NC}"
	else
		echo -e "${RED}✗ Failed to create 'Research Data' permission set (HTTP $code): $body${NC}" >&2
		return 1
	fi
}

seed_local_research_agent() {
	local agent_body existing ids current state method url response code body action
	agent_body="{
    \"display_name\": \"Local Research Agent\",
    \"description\": \"Agent issued local tokens (no upstream client_id)\",
    \"governance_url\": \"https://example.com/local-agent/governance\",
    \"user_documentation_url\": \"https://example.com/local-agent/docs\",
    \"redirect_uris\": [\"http://localhost:9002/oauth2/callback\"],
    \"consent_granularity\": \"capabilities\",
    \"service_requirements\": [{\"service_id\": \"${MOCK_SERVICE_ID}\", \"requirement_type\": \"optional\", \"require_all_scopes\": true}],
    \"permission_sets\": [
      {\"permission_set_id\": \"${PS_IDENTITY_ID}\", \"requirement_type\": \"optional\"},
      {\"permission_set_id\": \"${PS_RESEARCH_ID}\", \"requirement_type\": \"optional\", \"capabilities\": [
        {\"capability_id\": \"compose-local-research-read\", \"requirement_type\": \"optional\"},
        {\"capability_id\": \"compose-local-research-write\", \"requirement_type\": \"optional\"}
      ]}
    ]
  }"
	existing=$(curl -fsS "${ADMIN_API}/agents") || return 1
	if command -v jq >/dev/null 2>&1; then
		ids=$(printf '%s' "$existing" | jq -r '.[] | select(.display_name == "Local Research Agent" and .governance_url == "https://example.com/local-agent/governance" and .client_id == null) | .id') || return 1
	else
		ids=$(printf '%s' "$existing" | python3 -c '
import json, sys
for agent in json.load(sys.stdin):
    if agent.get("display_name") == "Local Research Agent" and agent.get("governance_url") == "https://example.com/local-agent/governance" and agent.get("client_id") is None:
        print(agent["id"])
') || return 1
	fi
	if [[ "$ids" == *$'\n'* ]]; then
		echo -e "${RED}✗ More than one seeded Local Research Agent; cannot update unambiguously${NC}" >&2
		return 1
	fi
	method=POST
	url="${ADMIN_API}/agents"
	if [ -n "$ids" ]; then
		LOCAL_AGENT_ID="$ids"
		current=$(curl -fsS "${ADMIN_API}/agents/${LOCAL_AGENT_ID}") || return 1
		if command -v jq >/dev/null 2>&1; then
			state=$(printf '%s' "$current" | jq -r --arg identity "$PS_IDENTITY_ID" --arg research "$PS_RESEARCH_ID" --arg mock "$MOCK_SERVICE_ID" '
  if .consent_granularity == "capabilities" and any(.permission_sets[]; .permission_set_id == $research) then "ready"
  elif .consent_granularity == "services"
    and .description == "Agent issued local tokens (no upstream client_id)"
    and .user_documentation_url == "https://example.com/local-agent/docs"
    and .redirect_uris == ["http://localhost:9002/oauth2/callback"]
    and .permission_sets == [{"permission_set_id": $identity, "requirement_type": "optional"}]
    and (.service_requirements | map(del(.service_name))) == [{"service_id": $mock, "requirement_type": "optional", "required_scopes": ["profile", "email"]}]
    and .canonical_id == null and .external_id == null and .agent_interface_url == null
    and ((.allowed_scopes // []) | length == 0) and ((.client_uris // []) | length == 0)
    and ((.metadata // {}) | length == 0)
  then "legacy" else "custom" end
') || return 1
		else
			state=$(printf '%s' "$current" | python3 -c '
import json, sys
agent = json.load(sys.stdin)
identity, research, mock = sys.argv[1:]
if agent.get("consent_granularity") == "capabilities" and any(entry.get("permission_set_id") == research for entry in agent["permission_sets"]):
    print("ready")
elif (agent.get("consent_granularity") == "services"
      and agent.get("description") == "Agent issued local tokens (no upstream client_id)"
      and agent.get("user_documentation_url") == "https://example.com/local-agent/docs"
      and agent.get("redirect_uris") == ["http://localhost:9002/oauth2/callback"]
      and agent.get("permission_sets") == [{"permission_set_id": identity, "requirement_type": "optional"}]
      and [{k: v for k, v in item.items() if k != "service_name"} for item in agent.get("service_requirements", [])] == [{"service_id": mock, "requirement_type": "optional", "required_scopes": ["profile", "email"]}]
      and all(agent.get(key) is None for key in ("canonical_id", "external_id", "agent_interface_url"))
      and not agent.get("allowed_scopes") and not agent.get("client_uris") and not agent.get("metadata")):
    print("legacy")
else:
    print("custom")
' "$PS_IDENTITY_ID" "$PS_RESEARCH_ID" "$MOCK_SERVICE_ID") || return 1
		fi
		if [ "$state" = "ready" ]; then
			echo -e "${YELLOW}✓ Local Research Agent already uses capabilities (ID: $LOCAL_AGENT_ID)${NC}"
			return 0
		fi
		if [ "$state" != "legacy" ]; then
			echo -e "${RED}✗ Local Research Agent differs from the original seed; leaving it unchanged (ID: $LOCAL_AGENT_ID)${NC}" >&2
			return 1
		fi
		method=PUT
		url="${ADMIN_API}/agents/${LOCAL_AGENT_ID}"
	fi
	response=$(curl -s -X "$method" "$url" -H "Content-Type: application/json" -w "\n%{http_code}" -d "$agent_body")
	code=$(echo "$response" | tail -n1)
	body=$(echo "$response" | sed '$d')
	if { [ "$method" = "POST" ] && [ "$code" = "201" ]; } || { [ "$method" = "PUT" ] && [ "$code" = "200" ]; }; then
		LOCAL_AGENT_ID=$(printf '%s' "$body" | grep -o '"id":"[^"]*"' | head -1 | cut -d'"' -f4)
		if [ "$method" = "PUT" ]; then action=updated; else action=created; fi
		echo -e "${GREEN}✓ Local Research Agent $action (ID: $LOCAL_AGENT_ID)${NC}"
	else
		echo -e "${RED}✗ Failed to save Local Research Agent (HTTP $code): $body${NC}" >&2
		return 1
	fi
}

# Compose keeps PostgreSQL records across restarts. Update only the unchanged local
# sample in place; leave other persisted agents and their grants untouched.
if lookup_id_by_field "services" "client_id" "weather-api-client" >/dev/null 2>&1; then
	MOCK_SERVICE_ID=$(lookup_id_by_field "services" "client_id" "mock-oauth2-client-dev")
	PS_IDENTITY_ID=$(lookup_id_by_field "permission-sets" "name" "Identity Access")
	ensure_local_research_data
	seed_local_research_agent
	echo -e "${YELLOW}✓ Existing development data retained${NC}"
	exit 0
fi



# ==========================================
# Step 1: Register Mock OAuth2 Service
# ==========================================
echo "========================================="
echo "Step 1: Registering Mock OAuth2 Service"
echo "========================================="
echo ""

echo "Registering mock OAuth2 service..."
SERVICE_RESPONSE=$(curl -s -X POST "${ADMIN_API}/services" \
	-H "Content-Type: application/json" \
	-H "X-Remote-User: admin@example.com" \
	-w "\n%{http_code}" \
	-d "{
    \"display_name\": \"Mock OAuth2 Service (Dev)\",
    \"icon_svg\": \"<svg fill=\\\"#ff6900\\\" viewBox=\\\"0 0 24 24\\\" xmlns=\\\"http://www.w3.org/2000/svg\\\"><path d=\\\"m5.27 24c-.88 0-1.36-.2-1.62-.36-.36-.21-1.02-.75-1.62-2.33a27.06 27.06 0 0 1 -1.54-9.31c.02-3.66.59-6.76 1.54-9.3.6-1.6 1.26-2.14 1.62-2.35.26-.14.74-.35 1.62-.35.33 0 .72.03 1.18.1a26.1 26.1 0 0 1 8.7 3.3h.01a26.4 26.4 0 0 1 7.16 6.01c1.06 1.32 1.19 2.17 1.19 2.59s-.13 1.27-1.19 2.59a26.4 26.4 0 0 1 -7.16 6h-.01a26.03 26.03 0 0 1 -8.7 3.3c-.46.08-.85.11-1.18.11z\\\"/></svg>\",
    \"client_id\": \"mock-oauth2-client-dev\",
    \"client_secret\": \"mock-oauth2-secret-12345\",
    \"issuer_uri\": \"http://localhost:9000\",
    \"discovery\": {\"enable_discovery\": false},
    \"endpoints\": {
      \"token_endpoint\": \"${MOCK_SERVER_TOKEN_URL}/oauth/token\",
      \"authorize_endpoint\": \"${MOCK_SERVER_AUTHORIZE_URL}/oauth/authorize\"
    },
    \"scopes\": [
      {\"scope_value\": \"profile\", \"description\": \"Access user profile\"},
      {\"scope_value\": \"email\", \"description\": \"Access email address\"},
      {\"scope_value\": \"read\", \"description\": \"Read data\"},
      {\"scope_value\": \"write\", \"description\": \"Write data\"}
    ],
    \"protected_resources\": [\"http://agentgateway:4000/mcp\"]
  }")

HTTP_CODE=$(echo "$SERVICE_RESPONSE" | tail -n1)
RESPONSE_BODY=$(echo "$SERVICE_RESPONSE" | sed '$d')

if [ "$HTTP_CODE" = "201" ]; then
	MOCK_SERVICE_ID=$(echo "$RESPONSE_BODY" | grep -o '"id":"[^"]*"' | head -1 | cut -d'"' -f4)
	echo -e "${GREEN}✓ Mock OAuth2 service registered (ID: $MOCK_SERVICE_ID)${NC}"
elif [ "$HTTP_CODE" = "409" ]; then
	MOCK_SERVICE_ID=$(lookup_id_by_field "services" "client_id" "mock-oauth2-client-dev")
	echo -e "${YELLOW}✓ Mock OAuth2 service already exists (ID: $MOCK_SERVICE_ID)${NC}"
else
	echo -e "${RED}✗ Failed to register Mock OAuth2 service${NC}"
	echo "  HTTP Status: $HTTP_CODE"
	echo "  Response: $RESPONSE_BODY"
	exit 1
fi
echo ""

# ==========================================
# Step 2: Create Third-Party Services
# ==========================================
echo "========================================="
echo "Step 2: Creating Third-Party Services"
echo "========================================="
echo ""

# Create Weather API Service
echo "Creating Weather API service..."
SERVICE_RESPONSE=$(curl -s -X POST "${ADMIN_API}/services" \
	-H "Content-Type: application/json" \
	-w "\n%{http_code}" \
	-d '{
    "display_name": "Weather API",
    "client_id": "weather-api-client",
    "client_secret": "weather-secret-12345",
    "issuer_uri": "https://auth.weather-api.example.com",
    "discovery": {"enable_discovery": false},
    "endpoints": {
      "token_endpoint": "https://auth.weather-api.example.com/oauth/token",
      "authorize_endpoint": "https://auth.weather-api.example.com/oauth/authorize"
    },
    "scopes": [
      {"scope_value": "weather.read",     "description": "Read current weather conditions"},
      {"scope_value": "weather.forecast", "description": "Access weather forecasts"},
      {"scope_value": "weather.alerts",   "description": "Receive weather alerts"}
    ]
  }')

HTTP_CODE=$(echo "$SERVICE_RESPONSE" | tail -n1)
RESPONSE_BODY=$(echo "$SERVICE_RESPONSE" | sed '$d')

if [ "$HTTP_CODE" = "201" ]; then
	WEATHER_SERVICE_ID=$(echo "$RESPONSE_BODY" | grep -o '"id":"[^"]*"' | head -1 | cut -d'"' -f4)
	echo -e "${GREEN}✓ Weather API service created (ID: $WEATHER_SERVICE_ID)${NC}"
elif [ "$HTTP_CODE" = "409" ]; then
	WEATHER_SERVICE_ID=$(lookup_id_by_field "services" "client_id" "weather-api-client")
	echo -e "${YELLOW}✓ Weather API service already exists (ID: $WEATHER_SERVICE_ID)${NC}"
else
	echo -e "${RED}✗ Failed to create Weather API service${NC}"
	echo "  HTTP Status: $HTTP_CODE"
	echo "  Response: $RESPONSE_BODY"
	exit 1
fi
echo ""

# Create Calendar API Service
echo "Creating Calendar API service..."
SERVICE_RESPONSE=$(curl -s -X POST "${ADMIN_API}/services" \
	-H "Content-Type: application/json" \
	-w "\n%{http_code}" \
	-d '{
    "display_name": "Calendar API",
    "client_id": "calendar-api-client",
    "client_secret": "calendar-secret-67890",
    "issuer_uri": "https://auth.calendar-api.example.com",
    "discovery": {"enable_discovery": false},
    "endpoints": {
      "token_endpoint": "https://auth.calendar-api.example.com/oauth/token",
      "authorize_endpoint": "https://auth.calendar-api.example.com/oauth/authorize"
    },
    "scopes": [
      {"scope_value": "calendar.read",            "description": "Read calendar events"},
      {"scope_value": "calendar.write",           "description": "Create and modify calendar events"},
      {"scope_value": "calendar.events.readonly", "description": "Read-only access to calendar events"}
    ]
  }')

HTTP_CODE=$(echo "$SERVICE_RESPONSE" | tail -n1)
RESPONSE_BODY=$(echo "$SERVICE_RESPONSE" | sed '$d')

if [ "$HTTP_CODE" = "201" ]; then
	CALENDAR_SERVICE_ID=$(echo "$RESPONSE_BODY" | grep -o '"id":"[^"]*"' | head -1 | cut -d'"' -f4)
	echo -e "${GREEN}✓ Calendar API service created (ID: $CALENDAR_SERVICE_ID)${NC}"
elif [ "$HTTP_CODE" = "409" ]; then
	CALENDAR_SERVICE_ID=$(lookup_id_by_field "services" "client_id" "calendar-api-client")
	echo -e "${YELLOW}✓ Calendar API service already exists (ID: $CALENDAR_SERVICE_ID)${NC}"
else
	echo -e "${RED}✗ Failed to create Calendar API service${NC}"
	echo "  HTTP Status: $HTTP_CODE"
	echo "  Response: $RESPONSE_BODY"
	exit 1
fi
echo ""

# Create Email API Service
echo "Creating Email API service..."
SERVICE_RESPONSE=$(curl -s -X POST "${ADMIN_API}/services" \
	-H "Content-Type: application/json" \
	-w "\n%{http_code}" \
	-d '{
    "display_name": "Email API",
    "client_id": "email-api-client",
    "client_secret": "email-secret-abcde",
    "issuer_uri": "https://auth.email-api.example.com",
    "discovery": {"enable_discovery": false},
    "endpoints": {
      "token_endpoint": "https://auth.email-api.example.com/oauth/token",
      "authorize_endpoint": "https://auth.email-api.example.com/oauth/authorize"
    },
    "scopes": [
      {"scope_value": "email.read",    "description": "Read email messages"},
      {"scope_value": "email.send",    "description": "Send email messages"},
      {"scope_value": "email.compose", "description": "Compose draft emails"}
    ]
  }')

HTTP_CODE=$(echo "$SERVICE_RESPONSE" | tail -n1)
RESPONSE_BODY=$(echo "$SERVICE_RESPONSE" | sed '$d')

if [ "$HTTP_CODE" = "201" ]; then
	echo -e "${GREEN}✓ Email API service created${NC}"
elif [ "$HTTP_CODE" = "409" ]; then
	echo -e "${YELLOW}✓ Email API service already exists${NC}"
else
	echo -e "${RED}✗ Failed to create Email API service${NC}"
	echo "  HTTP Status: $HTTP_CODE"
	exit 1
fi
echo ""

# ==========================================
# Step 3: Create Capability Groups and Permission Sets
# Services must exist before the capabilities that reference them, and
# capabilities must exist before the permission sets that compose them.
# ==========================================
echo "========================================="
echo "Step 3: Creating Capability Groups and Permission Sets"
echo "========================================="
echo ""

echo "Creating 'Identity' capability group..."
ensure_capability_group "identity" "Identity" "{
    \"canonical_id\": \"identity\",
    \"name\": \"Identity\",
    \"description\": \"Profile and email address from the identity provider\",
    \"capabilities\": [
      {
        \"canonical_id\": \"identity-profile-read\",
        \"name\": \"Read profile and email\",
        \"description\": \"Read your profile and email address\",
        \"read_only\": true,
        \"service_scopes\": [
          {\"service_id\": \"${MOCK_SERVICE_ID}\", \"scopes\": [\"profile\", \"email\"]}
        ]
      }
    ]
  }"

echo "Creating 'Weather' capability group..."
ensure_capability_group "weather" "Weather" "{
    \"canonical_id\": \"weather\",
    \"name\": \"Weather\",
    \"description\": \"Weather conditions and forecasts\",
    \"capabilities\": [
      {
        \"canonical_id\": \"weather-read\",
        \"name\": \"Read weather\",
        \"description\": \"Read current weather conditions and forecasts\",
        \"read_only\": true,
        \"service_scopes\": [
          {\"service_id\": \"${WEATHER_SERVICE_ID}\", \"scopes\": [\"weather.read\", \"weather.forecast\"]}
        ]
      },
      {
        \"canonical_id\": \"weather-alerts-read\",
        \"name\": \"Read weather alerts\",
        \"description\": \"Read weather alerts for your area\",
        \"read_only\": true,
        \"service_scopes\": [
          {\"service_id\": \"${WEATHER_SERVICE_ID}\", \"scopes\": [\"weather.alerts\"]}
        ]
      }
    ]
  }"

echo "Creating 'Calendar' capability group..."
ensure_capability_group "calendar" "Calendar" "{
    \"canonical_id\": \"calendar\",
    \"name\": \"Calendar\",
    \"description\": \"Calendar events\",
    \"capabilities\": [
      {
        \"canonical_id\": \"calendar-sync\",
        \"name\": \"Sync calendar events\",
        \"description\": \"Read and write calendar events\",
        \"read_only\": false,
        \"service_scopes\": [
          {\"service_id\": \"${CALENDAR_SERVICE_ID}\", \"scopes\": [\"calendar.read\", \"calendar.write\"]}
        ]
      },
      {
        \"canonical_id\": \"calendar-view\",
        \"name\": \"View calendar events\",
        \"description\": \"Read calendar events without changing them\",
        \"read_only\": true,
        \"service_scopes\": [
          {\"service_id\": \"${CALENDAR_SERVICE_ID}\", \"scopes\": [\"calendar.read\"]}
        ]
      }
    ]
  }"
echo ""

# PS1: "Identity Access" (mandatory) — covers profile + email from Mock OAuth2
echo "Creating 'Identity Access' permission set (mandatory)..."
PS_RESPONSE=$(curl -s -X POST "${ADMIN_API}/permission-sets" \
	-H "Content-Type: application/json" \
	-w "\n%{http_code}" \
	-d "{
    \"name\": \"Identity Access\",
    \"description\": \"Access your profile and email address from the identity provider\",
    \"capabilities\": [
      {\"capability_id\": \"identity-profile-read\", \"requirement_type\": \"optional\"}
    ]
  }")

PS_HTTP=$(echo "$PS_RESPONSE" | tail -n1)
PS_BODY=$(echo "$PS_RESPONSE" | sed '$d')

if [ "$PS_HTTP" = "201" ]; then
	PS_IDENTITY_ID=$(echo "$PS_BODY" | grep -o '"id":"[^"]*"' | head -1 | cut -d'"' -f4)
	echo -e "${GREEN}✓ 'Identity Access' permission set created (ID: $PS_IDENTITY_ID)${NC}"
elif [ "$PS_HTTP" = "409" ]; then
	PS_IDENTITY_ID=$(lookup_id_by_field "permission-sets" "name" "Identity Access")
	echo -e "${YELLOW}✓ 'Identity Access' permission set already exists (ID: $PS_IDENTITY_ID)${NC}"
else
	echo -e "${RED}✗ Failed to create 'Identity Access' permission set (HTTP $PS_HTTP): $PS_BODY${NC}" >&2
	exit 1
fi
ensure_local_research_data

# PS2: "Weather Access" (optional) — always reads conditions and forecasts when selected;
# weather alerts can be selected separately.
echo "Creating 'Weather Access' permission set (optional, capability: mandatory)..."
PS_RESPONSE=$(curl -s -X POST "${ADMIN_API}/permission-sets" \
	-H "Content-Type: application/json" \
	-w "\n%{http_code}" \
	-d "{
    \"name\": \"Weather Access\",
    \"description\": \"Read weather conditions, forecasts, and optionally alerts\",
    \"capabilities\": [
      {\"capability_id\": \"weather-read\", \"requirement_type\": \"mandatory\"},
      {\"capability_id\": \"weather-alerts-read\", \"requirement_type\": \"optional\"}
    ]
  }")

PS_HTTP=$(echo "$PS_RESPONSE" | tail -n1)
PS_BODY=$(echo "$PS_RESPONSE" | sed '$d')

if [ "$PS_HTTP" = "201" ]; then
	PS_WEATHER_ID=$(echo "$PS_BODY" | grep -o '"id":"[^"]*"' | head -1 | cut -d'"' -f4)
	echo -e "${GREEN}✓ 'Weather Access' permission set created (ID: $PS_WEATHER_ID)${NC}"
elif [ "$PS_HTTP" = "409" ]; then
	PS_WEATHER_ID=$(lookup_id_by_field "permission-sets" "name" "Weather Access")
	echo -e "${YELLOW}✓ 'Weather Access' permission set already exists (ID: $PS_WEATHER_ID)${NC}"
else
	echo -e "${RED}✗ Failed to create 'Weather Access' permission set (HTTP $PS_HTTP)${NC}"
	echo "  Response: $PS_BODY"
	PS_WEATHER_ID=""
fi

# PS3: "Calendar Sync" (optional) — viewing is read-only; syncing can write events.
echo "Creating 'Calendar Sync' permission set (optional)..."
PS_RESPONSE=$(curl -s -X POST "${ADMIN_API}/permission-sets" \
	-H "Content-Type: application/json" \
	-w "\n%{http_code}" \
	-d "{
    \"name\": \"Calendar Sync\",
    \"description\": \"View calendar events and optionally sync changes\",
    \"capabilities\": [
      {\"capability_id\": \"calendar-view\", \"requirement_type\": \"optional\"},
      {\"capability_id\": \"calendar-sync\", \"requirement_type\": \"optional\"}
    ]
  }")

PS_HTTP=$(echo "$PS_RESPONSE" | tail -n1)
PS_BODY=$(echo "$PS_RESPONSE" | sed '$d')

if [ "$PS_HTTP" = "201" ]; then
	PS_CALENDAR_ID=$(echo "$PS_BODY" | grep -o '"id":"[^"]*"' | head -1 | cut -d'"' -f4)
	echo -e "${GREEN}✓ 'Calendar Sync' permission set created (ID: $PS_CALENDAR_ID)${NC}"
elif [ "$PS_HTTP" = "409" ]; then
	PS_CALENDAR_ID=$(lookup_id_by_field "permission-sets" "name" "Calendar Sync")
	echo -e "${YELLOW}✓ 'Calendar Sync' permission set already exists (ID: $PS_CALENDAR_ID)${NC}"
else
	echo -e "${RED}✗ Failed to create 'Calendar Sync' permission set (HTTP $PS_HTTP)${NC}"
	echo "  Response: $PS_BODY"
	PS_CALENDAR_ID=""
fi
echo ""

# ==========================================
# Step 4: Create Simple Agents
# FR-006: all agents require at least one permission set declaration. Simple agents
# here have no service requirements; they reference "Identity Access" as optional so
# users can optionally connect an identity provider without being forced to.
# ==========================================
echo "========================================="
echo "Step 4: Creating Simple Agents"
echo "========================================="
echo ""

if [ -z "$PS_IDENTITY_ID" ]; then
	echo -e "${YELLOW}Skipping simple agents — 'Identity Access' PS not available (endpoint may not be implemented yet)${NC}"
	echo ""
else

	echo "Creating Weather Assistant agent..."
	AGENT_RESPONSE=$(curl -s -X POST "${ADMIN_API}/agents" \
		-H "Content-Type: application/json" \
		-w "\n%{http_code}" \
		-d "{
    \"client_id\": \"weather-assistant-001\",
    \"display_name\": \"Weather Assistant\",
    \"description\": \"AI assistant that helps you check weather forecasts and conditions\",
    \"governance_url\": \"https://example.com/weather-assistant/governance\",
    \"user_documentation_url\": \"https://example.com/weather-assistant/docs\",
    \"agent_interface_url\": \"https://example.com/weather-assistant\",
    \"service_requirements\": [
      {
        \"service_id\": \"${MOCK_SERVICE_ID}\",
        \"requirement_type\": \"optional\",
        \"required_scopes\": [\"profile\", \"email\"]
      }
    ],
    \"permission_sets\": [
      {\"permission_set_id\": \"${PS_IDENTITY_ID}\", \"requirement_type\": \"optional\"}
    ]
  }")

	HTTP_CODE=$(echo "$AGENT_RESPONSE" | tail -n1)
	if [ "$HTTP_CODE" = "201" ]; then
		echo -e "${GREEN}✓ Weather Assistant created${NC}"
	elif [ "$HTTP_CODE" = "409" ]; then
		echo -e "${YELLOW}✓ Weather Assistant already exists${NC}"
	else
		echo -e "${RED}✗ Failed to create Weather Assistant (HTTP $HTTP_CODE)${NC}"
		exit 1
	fi
	echo ""

	echo "Creating Task Manager agent..."
	AGENT_RESPONSE=$(curl -s -X POST "${ADMIN_API}/agents" \
		-H "Content-Type: application/json" \
		-w "\n%{http_code}" \
		-d "{
    \"client_id\": \"task-manager-agent\",
    \"display_name\": \"Task Manager Pro\",
    \"description\": \"Intelligent task management assistant that helps organize your work\",
    \"governance_url\": \"https://example.com/task-manager/governance\",
    \"user_documentation_url\": \"https://example.com/task-manager/docs\",
    \"service_requirements\": [
      {
        \"service_id\": \"${MOCK_SERVICE_ID}\",
        \"requirement_type\": \"optional\",
        \"required_scopes\": [\"profile\", \"email\"]
      }
    ],
    \"permission_sets\": [
      {\"permission_set_id\": \"${PS_IDENTITY_ID}\", \"requirement_type\": \"optional\"}
    ]
  }")

	HTTP_CODE=$(echo "$AGENT_RESPONSE" | tail -n1)
	if [ "$HTTP_CODE" = "201" ]; then
		echo -e "${GREEN}✓ Task Manager Pro created${NC}"
	elif [ "$HTTP_CODE" = "409" ]; then
		echo -e "${YELLOW}✓ Task Manager Pro already exists${NC}"
	else
		echo -e "${RED}✗ Failed to create Task Manager Pro (HTTP $HTTP_CODE)${NC}"
		exit 1
	fi
	echo ""

fi # end PS_IDENTITY_ID guard

# ==========================================
# Step 5: Create Capability Consent Sample Agent
# ==========================================
echo "========================================="
echo "Step 5: Creating Capability Consent Sample Agent"
echo "========================================="
echo ""

if [ -z "$PS_IDENTITY_ID" ] || [ -z "$PS_WEATHER_ID" ] || [ -z "$PS_CALENDAR_ID" ]; then
	echo -e "${RED}✗ Cannot create Sample Agent without all three permission sets${NC}"
	exit 1
fi
AGENT_BODY="{
    \"client_id\": \"upstream-oauth2-client\",
    \"display_name\": \"Sample Agent\",
    \"description\": \"Demo agent for read-only mode and capability-level consent\",
    \"governance_url\": \"https://example.com/sample-agent/governance\",
    \"user_documentation_url\": \"https://example.com/sample-agent/docs\",
    \"agent_interface_url\": \"http://localhost:3000\",
    \"redirect_uris\": [\"http://localhost:9002/oauth2/callback\"],
    \"consent_granularity\": \"capabilities\",
    \"service_requirements\": [
      {
        \"service_id\": \"${MOCK_SERVICE_ID}\",
        \"requirement_type\": \"mandatory\",
        \"required_scopes\": [\"profile\", \"email\"]
      },
      {
        \"service_id\": \"${WEATHER_SERVICE_ID}\",
        \"requirement_type\": \"optional\",
        \"require_all_scopes\": true
      },
      {
        \"service_id\": \"${CALENDAR_SERVICE_ID}\",
        \"requirement_type\": \"optional\",
        \"require_all_scopes\": true
      }
    ],
    \"permission_sets\": [
      {
        \"permission_set_id\": \"${PS_IDENTITY_ID}\",
        \"requirement_type\": \"mandatory\",
        \"capabilities\": [
          {\"capability_id\": \"identity-profile-read\", \"requirement_type\": \"mandatory\"}
        ]
      },
      {
        \"permission_set_id\": \"${PS_WEATHER_ID}\",
        \"requirement_type\": \"optional\",
        \"capabilities\": [
          {\"capability_id\": \"weather-read\", \"requirement_type\": \"mandatory\"},
          {\"capability_id\": \"weather-alerts-read\", \"requirement_type\": \"optional\"}
        ]
      },
      {
        \"permission_set_id\": \"${PS_CALENDAR_ID}\",
        \"requirement_type\": \"optional\",
        \"capabilities\": [
          {\"capability_id\": \"calendar-view\", \"requirement_type\": \"optional\"},
          {\"capability_id\": \"calendar-sync\", \"requirement_type\": \"optional\"}
        ]
      }
    ]
  }"
	echo "Creating Sample Agent with capability-level consent..."

AGENT_RESPONSE=$(curl -s -X POST "${ADMIN_API}/agents" \
	-H "Content-Type: application/json" \
	-w "\n%{http_code}" \
	-d "$AGENT_BODY")

HTTP_CODE=$(echo "$AGENT_RESPONSE" | tail -n1)
RESPONSE_BODY=$(echo "$AGENT_RESPONSE" | sed '$d')

if [ "$HTTP_CODE" = "201" ]; then
	AGENT_ID=$(echo "$RESPONSE_BODY" | grep -o '"id":"[^"]*"' | head -1 | cut -d'"' -f4)
	echo -e "${GREEN}✓ Sample Agent created (ID: $AGENT_ID)${NC}"
	echo "  Service requirements:"
	echo "    - Mock OAuth2 Service (mandatory)"
	echo "    - Weather API         (optional)"
	echo "    - Calendar API        (optional)"
	echo "  Permission sets: Identity Access (mandatory), Weather Access and Calendar Sync (optional)"
	echo "  Capability screen: Read-only mode, optional weather alerts and calendar sync"
elif [ "$HTTP_CODE" = "409" ]; then
	echo -e "${YELLOW}✓ Sample Agent already exists${NC}"
	AGENT_IDS=$(curl -s "${ADMIN_API}/agents" -H "X-Remote-User: admin@example.com" | grep -o '"id":"[^"]*","client_id":"upstream-oauth2-client"' | grep -o '"id":"[^"]*"' | cut -d'"' -f4)
	AGENT_ID=$(printf '%s\n' "$AGENT_IDS" | sed -n '1p')
	SECOND_ID=$(printf '%s\n' "$AGENT_IDS" | sed -n '2p')
	if [ -n "$SECOND_ID" ]; then
		echo -e "${RED}✗ Multiple agents found for client_id=upstream-oauth2-client; cannot resolve unambiguously${NC}"
		exit 1
	fi
	echo "  Agent ID: $AGENT_ID"
else
	echo -e "${RED}✗ Failed to create Sample Agent${NC}"
	echo "  HTTP Status: $HTTP_CODE"
	echo "  Response: $RESPONSE_BODY"
	exit 1
fi
echo ""

# ==========================================
# Step 6: Create Local and CIMD Agents
# Local agent: no client_id, no client_uris -> broker issues tokens locally.
# CIMD agent:  no client_id, client_uris set -> broker resolves via CIMD fetch.
#   client_uris points to the cimd-mock container (https://cimd-mock/oauth/client-metadata.json).
# ==========================================
echo "========================================="
echo "Step 6: Creating Local and CIMD Agents"
echo "========================================="
echo ""

seed_local_research_agent
echo ""

echo "Creating CIMD Demo Agent (placeholder client_uri — fetch will fail until mock server is available)..."
if [ -n "$PS_IDENTITY_ID" ]; then
	CIMD_PS_FIELD=", \"permission_sets\": [{\"permission_set_id\": \"${PS_IDENTITY_ID}\", \"requirement_type\": \"optional\"}]"
else
	CIMD_PS_FIELD=""
fi
if [ -n "$MOCK_SERVICE_ID" ]; then
	CIMD_SR_FIELD=", \"service_requirements\": [{\"service_id\": \"${MOCK_SERVICE_ID}\", \"requirement_type\": \"optional\", \"required_scopes\": [\"profile\", \"email\"]}]"
else
	CIMD_SR_FIELD=""
fi
AGENT_RESPONSE=$(curl -s -X POST "${ADMIN_API}/agents" \
	-H "Content-Type: application/json" \
	-w "\n%{http_code}" \
	-d "{
    \"display_name\": \"CIMD Demo Agent\",
    \"description\": \"Agent resolved via Client ID Metadata Document (placeholder URL)\",
    \"governance_url\": \"https://example.com/cimd-agent/governance\",
    \"user_documentation_url\": \"https://example.com/cimd-agent/docs\",
    \"redirect_uris\": [\"http://localhost:9002/oauth2/callback\"],
    \"client_uris\": [\"https://${CIMD_SERVER_HOST}/oauth/client-metadata.json\"]${CIMD_SR_FIELD}${CIMD_PS_FIELD}
  }")

HTTP_CODE=$(echo "$AGENT_RESPONSE" | tail -n1)
RESPONSE_BODY=$(echo "$AGENT_RESPONSE" | sed '$d')

if [ "$HTTP_CODE" = "201" ]; then
	CIMD_AGENT_ID=$(echo "$RESPONSE_BODY" | grep -o '"id":"[^"]*"' | head -1 | cut -d'"' -f4)
	echo -e "${GREEN}✓ CIMD Demo Agent created (ID: $CIMD_AGENT_ID)${NC}"
elif [ "$HTTP_CODE" = "409" ]; then
	echo -e "${YELLOW}✓ CIMD Demo Agent already exists${NC}"
else
	echo -e "${RED}✗ Failed to create CIMD Demo Agent (HTTP $HTTP_CODE)${NC}"
	echo "  Response: $RESPONSE_BODY"
	exit 1
fi
echo ""

if [ -n "$PS_IDENTITY_ID" ] && [ -n "$MOCK_SERVICE_ID" ]; then
	echo "Registering Visual Studio Code CIMD Agent..."
	AGENT_RESPONSE=$(curl -s -X POST "${ADMIN_API}/agents" \
		-H "Content-Type: application/json" \
		-w "\n%{http_code}" \
		-d "{
    \"display_name\": \"Visual Studio Code\",
    \"description\": \"Visual Studio Code CIMD client for the local MCP gateway.\",
    \"client_uris\": [\"https://vscode.dev/oauth/client-metadata.json\"],
    \"permission_sets\": [{\"permission_set_id\": \"${PS_IDENTITY_ID}\", \"requirement_type\": \"optional\"}],
    \"service_requirements\": [{\"service_id\": \"${MOCK_SERVICE_ID}\", \"requirement_type\": \"optional\", \"required_scopes\": [\"profile\", \"email\"]}]
  }")

	HTTP_CODE=$(echo "$AGENT_RESPONSE" | tail -n1)
	RESPONSE_BODY=$(echo "$AGENT_RESPONSE" | sed '$d')
	if [ "$HTTP_CODE" = "201" ]; then
		echo -e "${GREEN}✓ Visual Studio Code CIMD Agent created${NC}"
	elif [ "$HTTP_CODE" = "409" ]; then
		echo -e "${YELLOW}✓ Visual Studio Code CIMD URL already registered${NC}"
	else
		echo -e "${RED}✗ Failed to create Visual Studio Code CIMD Agent (HTTP $HTTP_CODE)${NC}"
		echo "  Response: $RESPONSE_BODY"
		exit 1
	fi
	echo "  Permission set: Identity Access (optional)"

	echo "Registering Claude Code CIMD Agent..."
	AGENT_RESPONSE=$(curl -s -X POST "${ADMIN_API}/agents" \
		-H "Content-Type: application/json" \
		-w "\n%{http_code}" \
		-d "{
    \"display_name\": \"Claude Code\",
    \"description\": \"Claude Code CIMD client for the local MCP gateway.\",
    \"client_uris\": [\"https://claude.ai/oauth/claude-code-client-metadata\"],
    \"permission_sets\": [{\"permission_set_id\": \"${PS_IDENTITY_ID}\", \"requirement_type\": \"optional\"}],
    \"service_requirements\": [{\"service_id\": \"${MOCK_SERVICE_ID}\", \"requirement_type\": \"optional\", \"required_scopes\": [\"profile\", \"email\"]}]
  }")

	HTTP_CODE=$(echo "$AGENT_RESPONSE" | tail -n1)
	RESPONSE_BODY=$(echo "$AGENT_RESPONSE" | sed '$d')
	if [ "$HTTP_CODE" = "201" ]; then
		echo -e "${GREEN}✓ Claude Code CIMD Agent created${NC}"
	elif [ "$HTTP_CODE" = "409" ]; then
		echo -e "${YELLOW}✓ Claude Code CIMD URL already registered${NC}"
	else
		echo -e "${RED}✗ Failed to create Claude Code CIMD Agent (HTTP $HTTP_CODE)${NC}"
		echo "  Response: $RESPONSE_BODY"
		exit 1
	fi
	echo "  Permission set: Identity Access (optional)"
else
	echo -e "${YELLOW}Skipping Visual Studio Code and Claude Code CIMD Agents: Identity Access or Mock OAuth2 Service is unavailable${NC}"
fi
echo ""

echo "========================================="
echo "Development Environment Setup Complete"
echo "========================================="
echo ""
echo "Summary:"
echo "  Agents:"
echo "    - Weather Assistant      (no service requirements)"
echo "    - Task Manager Pro       (no service requirements)"
echo "    - Sample Agent           (upstream-oauth2-client, proxy path)"
echo "        SR: Mock OAuth2 (mandatory), Weather API (optional), Calendar API (optional)"
echo "        PS: Identity Access (mandatory), Weather Access (optional), Calendar Sync (optional)"
echo "        UI: Capability-level consent with Read-only mode"
echo "    - Local Research Agent   (no client_id, local token issuance)"
echo "        PS: Identity Access and Research Data (optional)"
echo "        UI: Capability-level consent; Research Data has read-only and write choices"
echo "    - CIMD Demo Agent        (client_uris: https://${CIMD_SERVER_HOST}/oauth/client-metadata.json)"
if [ -n "$PS_IDENTITY_ID" ] && [ -n "$MOCK_SERVICE_ID" ]; then
	echo "    - Visual Studio Code      (client_uris: https://vscode.dev/oauth/client-metadata.json)"
	echo "    - Claude Code             (client_uris: https://claude.ai/oauth/claude-code-client-metadata)"
fi
echo ""
echo "  Services:"
echo "    - Mock OAuth2 Service    (mock-oauth2-client-dev)"
echo "    - Weather API            (weather-api-client)"
echo "    - Calendar API           (calendar-api-client)"
echo "    - Email API              (email-api-client)"
echo ""
echo "  Permission Sets:"
echo "    - Identity Access        (mandatory) — profile + email from Mock OAuth2"
echo "    - Weather Access         (optional)  — conditions, forecasts and optional alerts"
echo "    - Calendar Sync          (optional)  — view events, optionally write changes"
echo "    - Research Data          (optional)  — read data, optionally write changes"
echo ""
echo "Try capability selection in the consent UI at http://aib.localhost:3000:"
echo "  Sample Agent (Proxy Client):"
echo "    - Turn on Read-only mode to deselect calendar sync"
echo "    - Expand Weather Access to toggle alerts independently"
echo "  Local Research Agent (Local Client):"
echo "    - Expand Research Data to choose read-only or write access"
echo ""
echo "Access services at:"
echo "  - Frontend (consent UI): http://localhost:3000"
echo "  - Backend API:           http://localhost:8000"
echo "  - Admin API:             http://localhost:14000"
echo ""
