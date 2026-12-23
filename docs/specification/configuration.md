---
title: "Configuration"
description: Living specification of how a platform operator supplies the broker's settings and learns at startup when they are wrong. Every example on this page is checked against tests.
---

# Configuration

A platform operator gives the broker its settings before it serves a single request. This page
describes where the broker reads settings from, which source wins, and what the operator sees
when a setting is wrong. It describes the mechanism. The list of settings is in the
[configuration reference](../configuration.md).

:::note How to read this page
This is a living specification. A badge after a sentence links to the test that proves it and names its type:
"e2e test" for an acceptance scenario, "integration test", or "unit test". `just living-docs` runs the tests and fails when the page and the broker disagree.
Most tests behind this page are plain Go tests, which record no HTTP exchanges. The section about
authorization policies also cites acceptance scenarios and shows one recorded exchange. The
configuration snippets are illustrations copied from test fixtures and from `examples/config/`.
All values are synthetic.
:::

## The cast

An operator runs the broker in three environments. The settings that all environments share are
in a YAML file in version control. Each environment changes a few values with environment
variables. During an incident, the operator changes one value with a command-line flag and
restarts the broker.

The operator needs two guarantees. A value from a more specific source always wins. A wrong
value stops the broker at startup, with a message that names the setting.

## Four layers, and the more specific one wins

The broker reads each setting from four layers:

1. Built-in defaults.
2. The YAML file.
3. Environment variables. Their names start with `IDENTITY_BROKER_`.
4. Command-line flags.

A later layer overrides an earlier one, one setting at a time. `example:configuration.precedence.layers`

Take this YAML file (illustration, from the test fixture):

```yaml
log:
  level: debug
  format: text
server:
  enduser:
    port: 9000
    bind: "127.0.0.1"
    public_url: http://localhost:9000
```

and this environment and command line (illustration):

```bash
export IDENTITY_BROKER_SERVER_ENDUSER_PORT=9500
export IDENTITY_BROKER_LOG_LEVEL=warn
agentic-identity-broker --server.enduser.port=10000 --log-level=error
```

The test loads these settings four times and adds one layer each time:

| Layers present | End-user port | Bind address | Log level |
|---|---|---|---|
| Defaults only | [`8000`](assert:configuration.precedence.layers "facts.defaults_port") | [`::`](assert:configuration.precedence.layers "facts.defaults_bind") | [`info`](assert:configuration.precedence.layers "facts.defaults_log_level") |
| + YAML file | [`9000`](assert:configuration.precedence.layers "facts.yaml_port") | [`127.0.0.1`](assert:configuration.precedence.layers "facts.yaml_bind") | [`debug`](assert:configuration.precedence.layers "facts.yaml_log_level") |
| + environment variables | [`9500`](assert:configuration.precedence.layers "facts.env_port") | [`127.0.0.1`](assert:configuration.precedence.layers "facts.env_bind") | [`warn`](assert:configuration.precedence.layers "facts.env_log_level") |
| + flags | [`10000`](assert:configuration.precedence.layers "facts.flags_port") | [`127.0.0.1`](assert:configuration.precedence.layers "facts.flags_bind") | [`error`](assert:configuration.precedence.layers "facts.flags_log_level") |

The bind address stays [`127.0.0.1`](assert:configuration.precedence.layers "facts.env_bind == facts.flags_bind ? facts.flags_bind : 'differs'") in the last two rows. No environment variable and no flag
sets it, so the YAML value remains. A layer overrides only the settings that it names.

### "Off" and zero are values, not gaps

An override does not have to be a "larger" value. A YAML file can set a default-on switch to
[`false`](assert:configuration.precedence.false-and-zero "facts.response_enabled") and a rate to [`0`](assert:configuration.precedence.false-and-zero "facts.sampling_rate").
An environment variable can set [`false`](assert:configuration.precedence.false-and-zero "facts.response_enabled") and [`0`](assert:configuration.precedence.false-and-zero "facts.sampling_rate") over a YAML file that
says `true` and `0.5`. A flag can set [`false`](assert:configuration.precedence.false-and-zero "facts.response_enabled") over an environment variable that says `true`. `example:configuration.precedence.false-and-zero`
The broker never treats `false` or `0` from a higher layer as "not set".

## The YAML file

The environment variable `IDENTITY_BROKER_CONFIG_PATH` selects the YAML file. The complete
example files `examples/config/config.development.yaml`, `examples/config/config.staging.yaml`,
and `examples/config/trust-anchor-local-jwks.yaml` load this way, and the broker records each as
[a YAML source](assert:configuration.yaml.selected-by-environment "facts.yaml_source_recorded"). `example:configuration.yaml.selected-by-environment`

The file is optional. When the selected path names no file, the broker loads its settings from
the other layers and starts. `example:configuration.yaml.optional`

### References to environment variables

A YAML value can refer to an environment variable with `${NAME}`. The reference can be the whole
value or a part of it (illustration, from the test fixture):

```yaml
telemetry:
  resource_attributes:
    service: broker
    service.namespace: ${BROKER_RESOURCE_NAMESPACE}
  exporter:
    headers:
      x.vendor.token: Bearer ${BROKER_EXPORTER_TOKEN}
```

With `BROKER_RESOURCE_NAMESPACE=production`, the namespace attribute becomes [`production`](assert:configuration.substitution.resolved "facts.resource_attributes['service.namespace']"), and
the header becomes `Bearer ` followed by the value of `BROKER_EXPORTER_TOKEN`. The values next to
them [stay as written](assert:configuration.substitution.resolved "facts.resource_attributes['service'] == 'broker' && facts.resource_attributes['service.namespace.region'] == 'eu'"). `example:configuration.substitution.resolved`
This keeps a secret out of the file: the file names the variable, and the environment holds the
value.

A reference to a variable that is not set is an error. The broker does not replace it with an
empty text. The error names the variable:
[`environment variable 'TRUST_ANCHOR_TEST_UNSET' is not set`](assert:configuration.substitution.undefined "facts.error_message.contains('TRUST_ANCHOR_TEST_UNSET') && facts.error_message.contains('is not set')").
When the setting holds key material, the error does not repeat the value of the setting. `example:configuration.substitution.undefined`

## Files of environment variables

The broker also reads `.env` files from its working directory. A line such as
[`IDENTITY_BROKER_LOG_LEVEL=debug`](assert:configuration.env-file.loaded "'IDENTITY_BROKER_LOG_LEVEL=' + facts.log_level") sets [`log.level`](assert:configuration.env-file.loaded "'log.level' in facts.env_file_source_keys"), and
[`IDENTITY_BROKER_SERVER_ENDUSER_PORT=8200`](assert:configuration.env-file.loaded "'IDENTITY_BROKER_SERVER_ENDUSER_PORT=' + string(int(facts.enduser_port))") sets [`server.enduser.port`](assert:configuration.env-file.loaded "'server.enduser.port' in facts.env_file_source_keys"). The broker records the
file as a source with the settings that it supplied. `example:configuration.env-file.loaded`

## Flags

The broker has flags for the settings that an operator changes most often at the command line,
for example
[`--log-level`](assert:configuration.flags.recorded-as-source "'log.level' in facts.cli_source_keys"),
[`--log-format`](assert:configuration.flags.recorded-as-source "'log.format' in facts.cli_source_keys"),
[`--server.enduser.port`](assert:configuration.flags.recorded-as-source "'server.enduser.port' in facts.cli_source_keys"),
[`--server.enduser.bind`](assert:configuration.flags.recorded-as-source "'server.enduser.bind' in facts.cli_source_keys"),
[`--server.admin.port`](assert:configuration.flags.recorded-as-source "'server.admin.port' in facts.cli_source_keys"),
[`--server.admin.bind`](assert:configuration.flags.recorded-as-source "'server.admin.bind' in facts.cli_source_keys"), and
[`--server.shutdown.timeout`](assert:configuration.flags.recorded-as-source "'server.shutdown.timeout' in facts.cli_source_keys").
The broker records the flags as their own source and lists [exactly the settings](assert:configuration.flags.recorded-as-source "facts.cli_source_keys.size() == 7") that the command line set. `example:configuration.flags.recorded-as-source`

## A wrong setting stops the broker at startup

The broker checks the complete configuration before it opens a port. An operator learns of a
mistake from the start command, not from the first failed request.

A YAML file that is not valid YAML stops the start. The error says that [the configuration did not load](assert:configuration.startup.malformed-yaml "facts.error_message.contains('failed to load configuration')")
and that the file needs [valid YAML syntax](assert:configuration.startup.malformed-yaml "facts.error_message.contains('valid YAML syntax')"). `example:configuration.startup.malformed-yaml`

A value that is out of range also stops the start. With the end-user port set to `-1`, the error
names [`server.enduser.port`](assert:configuration.startup.invalid-value "facts.error_message.contains('failed to load configuration') && facts.error_message.contains('server.enduser.port')"). The admin port is still free afterwards: the broker did not start
one server and leave the other out. `example:configuration.startup.invalid-value`

The check also covers the form of a value. A duration needs a unit, such as `30s` or `500ms`. A
bare number is rejected, and the error [names the setting](assert:configuration.validation.duration-string "facts.error_message.contains('upstream_timeout')") and says that it expects [a duration](assert:configuration.validation.duration-string "facts.error_message.contains('duration')"): `example:configuration.validation.duration-string`

```yaml
oauth2_authorization_server:
  mode: proxy
  proxy:
    upstream_timeout: 30   # rejected: write 30s
```

Some settings have no default, and the broker does not start without them. The page
"Authorization server modes" describes the rules for `oauth2_authorization_server`. The page
"Trust anchors" describes key sets. The page "Broker credentials at a third-party service"
describes credential files. The page "Deployment" describes how Helm values become this
configuration.

## Authorization policies: CEL, OPA, or both

Two settings select a policy that authorizes a Privileged Client. Each one is a **Policy Point**:

| Policy Point | Setting | Described on the page |
|---|---|---|
| **Caller Policy** | `token_exchange.authorization` | "Token exchange" |
| One **Impersonation Rule** | `authorization` of an entry in `oauth2_authorization_server.impersonation.rules` | "Impersonation" |

Each Policy Point has a `type`. `cel` selects a CEL expression, `opa` selects a decision of an
Open Policy Agent (OPA) policy, and `cel+opa` selects a **Combined Policy**: the CEL expression
first and then the OPA decision, and both must allow. This section describes only what the broker
checks when it starts. The two pages in the table describe the decisions.

The example files `examples/config/token-exchange-cel-opa.yaml` and
`examples/config/impersonation-cel-opa.yaml` show a Combined Policy at each Policy Point. The
block that follows is an illustration made from the two files:

```yaml
token_exchange:
  authorization:
    type: cel+opa
    cel:
      expression: client_assertion.sub == "system:serviceaccount:gateway:agentgateway"
    opa:
      policy:
        config_file: /etc/aib/opa/token-exchange-bootstrap.yaml   # or path: a local bundle directory
oauth2_authorization_server:
  impersonation:
    opa:
      policy:
        config_file: /etc/aib/opa/impersonation-bootstrap.yaml
    rules:
      - name: governed-inventory
        authorization:
          type: cel+opa
          cel:
            expression: client_assertion.sub == "gateway-1" && actor_token.sub == "automation-worker"
          opa:
            package: company.impersonation
            decision: result
```

Both files load. The first gives the Caller Policy the type
[`cel+opa`](assert:configuration.policy.examples-load "facts.token_exchange_type") and the policy source
[`/etc/aib/opa/token-exchange-bootstrap.yaml`](assert:configuration.policy.examples-load "facts.token_exchange_config_file"). The second gives its first rule the type
[`cel+opa`](assert:configuration.policy.examples-load "facts.rule_type") with the package [`company.impersonation`](assert:configuration.policy.examples-load "facts.rule_package"), and the engine the policy source
[`/etc/aib/opa/impersonation-bootstrap.yaml`](assert:configuration.policy.examples-load "facts.impersonation_config_file"). `example:configuration.policy.examples-load`

The type of the Caller Policy follows the four layers like each other setting. The YAML file,
the environment variable `IDENTITY_BROKER_TOKEN_EXCHANGE_AUTHORIZATION_TYPE`, and the flag
`--token_exchange.authorization.type` can each set `cel+opa`, and the more specific layer wins
over a file or a variable that names another type. `example:configuration.policy.type-from-each-layer`

A configuration that does not use `cel+opa` needs no change. A Caller Policy without `type` is a
`cel` policy, and the broker makes no OPA decision for it. The types `cel` and `opa` start and
decide at both Policy Points as before. `example:configuration.policy.existing-unchanged`

### Two OPA engines that do not share anything

The broker has one OPA engine for each kind of Policy Point. The **Token-Exchange OPA Engine**
is configured in `token_exchange.authorization.opa`. The **Impersonation OPA Engine** is
configured in `oauth2_authorization_server.impersonation.opa` and serves every rule that has an
OPA stage. Each engine has its own policy source, its own `startup_timeout`, and its own
policies and data.

The acceptance suite gives the two engines different bundle servers. Each bundle allows only
with the data of its own engine. When both engines have admitted a first revision, `/ready`
answers [`200`](assert:configuration.policy.independent-engines "response.status where request.path == '/ready'") OK, and a token exchange and an impersonation request both get a token. The
operator then publishes a new token-exchange bundle that allows only with the data of the other
engine. The token exchange now gets
[`access_denied`](assert:configuration.policy.independent-engines "response.body.error where request.path == '/oauth2/token' && 'resource' in request.body && response.status != 200"), and the impersonation request still gets
[`200`](assert:configuration.policy.independent-engines "response.status where last") OK. The Impersonation OPA Engine admitted no new revision, and neither engine
downloaded the bundle of the other. `example:configuration.policy.independent-engines`

### An incomplete Combined Policy stops the broker

A broker that is configured for two stages never runs with one. At both Policy Points, the broker
does not start with the type `cel+opa` and:

- a CEL expression that is absent, empty, or only white space. The error names
  `token_exchange.authorization.cel.expression`, or `authorization.cel.expression` of the rule.
  The broker does not use `true` in place of the absent expression;
- no OPA policy source. For the Caller Policy, the error names
  `token_exchange.authorization.opa.policy`. The same error is given when the block has both
  `config_file` and `path`. For a rule, the error names
  `oauth2_authorization_server.impersonation.opa`.

The error about the policy source does not repeat the CEL expression. `example:configuration.policy.incomplete`

The type is exact, and the order of the two names is fixed. The values `opa+cel`, `CEL+OPA`,
`cel + opa`, and `cel,opa` stop the broker. The error names the `type` setting and lists `cel`,
`opa`, and `cel+opa`. `example:configuration.policy.unsupported-type`

### Settings of an engine that is not selected

The broker does not ignore a block that the type does not use. With the type `cel` and an `opa`
block, the error names the `opa` block. With the type `opa` and a `cel` block, the error names
the `cel` block. This is the same at both Policy Points. `example:configuration.policy.unselected-engine`
An operator who changes a type must therefore remove the block of the other engine in the same
change.

### The settings of the Token-Exchange OPA Engine

With the type `opa`, the broker checks each setting below `token_exchange.authorization.opa`
before it downloads a bundle. It does not start with:

- no policy source, or with both `policy.config_file` and `policy.path`;
- a policy source that is not an absolute path;
- a key that it does not know, below `opa` or below `opa.policy`. This includes the former keys
  `opa.policy_url` and `opa.policy_path`, also with an empty value;
- a `package` that starts with `data.` or that is not a list of Rego identifiers with dots
  between them, or a `decision` that is not one Rego identifier;
- a `startup_timeout` shorter than `1s` or longer than `5m`, or an `evaluation_timeout` shorter
  than `10ms` or longer than `5s`.

Each error names the full key, such as `token_exchange.authorization.opa.startup_timeout`, and
does not repeat the wrong value. `example:configuration.policy.engine-settings`

### Ready only after each engine has a policy

A policy source of the kind `config_file` tells an engine where to download its bundles. The
broker opens its ports before the first download ends. Until each engine with such a source has
admitted a first revision, `/health` answers [`200`](assert:configuration.policy.readiness "response.status where request.path == '/health'") OK and `/ready` answers
[`503`](assert:configuration.policy.readiness "response.status where request.path == '/ready' && response.body.status == 'starting'") Service Unavailable: `example:configuration.policy.readiness`

```http example="configuration.policy.readiness"
GET /ready HTTP/1.1

HTTP/1.1 503 Service Unavailable
Content-Type: application/json

{
  "status": "starting",
  "…": "…"
}
```

The acceptance suite configures a Combined Policy at both Policy Points and holds back the bundle
of one engine. When the bundle arrives in time, `/ready` answers
[`200`](assert:configuration.policy.readiness "response.status where request.path == '/ready' && response.body.status == 'healthy'") OK, and a token exchange and an impersonation request both get a token. When the
bundle does not arrive within the `startup_timeout` of that engine, the start fails. The error
names `token_exchange.authorization.opa.startup_timeout` or
`oauth2_authorization_server.impersonation.opa.startup_timeout`, so the operator sees which
engine has no policy. `/ready` still refuses after the failed start, and the broker made no
policy decision.

## Log level and format

Two settings control the broker's own log. `log.level` accepts
[`debug`](assert:configuration.log.level "facts.debug_rejected ? 'rejected' : 'debug'"),
[`info`](assert:configuration.log.level "facts.info_rejected ? 'rejected' : 'info'"),
[`warn`](assert:configuration.log.level "facts.warn_rejected ? 'rejected' : 'warn'"), and
[`error`](assert:configuration.log.level "facts.error_rejected ? 'rejected' : 'error'").
Other values, such as [`verbose`](assert:configuration.log.level "facts.verbose_rejected ? 'verbose' : 'accepted'"),
[`trace`](assert:configuration.log.level "facts.trace_rejected ? 'trace' : 'accepted'"), or
[an empty value](assert:configuration.log.level "facts.empty_rejected"), are rejected. `example:configuration.log.level`
`log.format` accepts [`text`](assert:configuration.log.format "facts.text_rejected ? 'rejected' : 'text'") and
[`json`](assert:configuration.log.format "facts.json_rejected ? 'rejected' : 'json'"), and rejects other values, such as
[`xml`](assert:configuration.log.format "facts.xml_rejected ? 'xml' : 'accepted'"). `example:configuration.log.format`
Without a value from any layer, the level is [`info`](assert:configuration.precedence.layers "facts.defaults_log_level"). `example:configuration.precedence.layers`

## What the broker reports about its configuration

For each source that it read, the broker keeps the type of the source, its path, and the settings
that it supplied. It writes the settings in the same dotted form that the YAML file and the
reference use, such as [`log.level`](assert:configuration.summary.yaml-keys "'log.level' in facts.yaml_source_keys") and
[`server.enduser.port`](assert:configuration.summary.yaml-keys "'server.enduser.port' in facts.yaml_source_keys"). A key that contains a dot of its
own, such as the resource attribute [`service.namespace`](assert:configuration.summary.yaml-keys "'telemetry.resource_attributes.service.namespace' in facts.yaml_source_keys"), stays readable in that list. `example:configuration.summary.yaml-keys`
At startup the broker prints a summary from this record, so the operator can see which source
supplied a value.

The summary must not leak a secret. The broker replaces a value with [`***REDACTED***`](assert:configuration.summary.redaction "facts.redacted_value") when the
name of its setting starts with `IDENTITY_BROKER_` or contains `PASSWORD`, `SECRET`, `TOKEN`,
`KEY`, `CREDENTIAL`, or `AUTH`, in upper or lower case. It shows other values, such as a log
level or a port, as they are. `example:configuration.summary.redaction`

## Not yet on this page

No test backs the following parts of the capability, so the page does not state them as facts:

- The order of the four `.env` files (`.env`, `.env.local`, and the two files for the environment
  that `GO_ENV` names), and the position of `.env` files in the order of layers.
- The `--config` flag as the way to select the YAML file, and its priority over
  `IDENTITY_BROKER_CONFIG_PATH`.
- The printed startup summary and the JSON record of loaded sources. The tests cover the
  redaction rule and the recorded sources, not the printed text.
- The effect of `log.level` and `log.format` on the log output.
- Default values in a reference, nested references, the rejection of circular references, and
  the rejection of shell command patterns in a value.
- For authorization policies: the environment variables and flags of the settings below
  `token_exchange.authorization.opa`, and the default values of `package`, `decision`, and the two
  timeouts. Unit tests cover them, and this page cites none of them.
- For authorization policies: the limits of the `evaluation_timeout` settings of an Impersonation
  Rule and of the `startup_timeout` of the Impersonation OPA Engine. The page "Impersonation"
  describes what the engine does when its policy source is wrong.

The list of settings, their environment variables, and their defaults is in the
[configuration reference](../configuration.md).

## Sources

The behavior on this page was decided in `specs/002-flexible-configuration/spec.md` and
`adrs/002-configuration-libraries.md`. The section about authorization policies was decided in
`specs/20261211-123753-opa-token-exchange/spec.md`,
`adrs/20261211-131810-opa-token-exchange-authorization.md`,
`specs/20261223-080512-cel-opa-policy-type/spec.md`, and
`adrs/20261223-081718-cel-opa-policy-type.md`. The operator reference is `docs/configuration.md`, with
examples in `examples/config/`. The tests are in `tests/integration/config_test.go`,
`internal/config/loader_test.go`, `internal/config/loader_trust_anchor_test.go`,
`internal/config/validator_test.go`, `internal/config/redactor_test.go`,
`internal/config/token_exchange_opa_test.go`, and
`cmd/agentic-identity-broker/root_test.go`. The scenarios are in
`tests/e2e/cel_opa_policy_test.go` and `tests/e2e/opa_token_exchange_authorization_test.go`.
