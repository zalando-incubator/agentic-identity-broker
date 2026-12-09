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
The tests behind this page are plain Go tests, so the page shows no recorded HTTP exchanges. The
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

The list of settings, their environment variables, and their defaults is in the
[configuration reference](../configuration.md).

## Sources

The behavior on this page was decided in `specs/002-flexible-configuration/spec.md` and
`adrs/002-configuration-libraries.md`. The operator reference is `docs/configuration.md`, with
examples in `examples/config/`. The tests are in `tests/integration/config_test.go`,
`internal/config/loader_test.go`, `internal/config/loader_trust_anchor_test.go`,
`internal/config/validator_test.go`, `internal/config/redactor_test.go`, and
`cmd/agentic-identity-broker/root_test.go`.
