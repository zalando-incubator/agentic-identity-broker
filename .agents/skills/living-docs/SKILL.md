---
name: living-docs
description: "Write, extend, or repair a living-documentation page under docs/specification/. Use when asked for living documentation, specification by example pages, or a capability page; when `just living-docs` reports stale, failed, unbound, or not-run examples; or when a change alters behavior that a page under docs/specification/ describes."
alwaysApply: false
---

# Living documentation

A page under `docs/specification/` describes one capability as it behaves today, in free prose with
concrete examples. `just living-docs` checks every example against the acceptance suite. You write
and maintain the prose. You never decide that an example is correct: only recorded evidence does.

## How the check works

- A test is bound to an example with an identifier `<page-slug>.<topic>.<case>`:
  - in the Ginkgo suites `tests/e2e/`, `tests/e2e/extproc/`, and `tests/e2e/frontend/`, add
    `example("<id>")` as a decorator of the `It`, next to any `Label(...)`;
  - in a plain Go test, such as those under `tests/integration/`, call
    `evidence.ForTest(t, "<id>")` first in the test (package
    `tools/livingdoc/evidence`). Call it in the function that makes the assertions and
    that skips when a tool is missing. A parent test does not count as skipped when its
    subtests skip, so a binding on such a parent reports a false pass.
- With `LIVING_DOCS_EVIDENCE_DIR` set, each bound test records its outcome to that directory. A
  scenario of the backend suite `tests/e2e/` also records every HTTP exchange that it makes through
  a `bootstrap.TestServer` method or through `helpers.HTTPClient()`. Requests made with another
  HTTP client are not recorded.
- A page cites an example in two ways. An inline marker in code font, `example:<id>`, says the
  preceding claim is proven by that test. A fenced `http` block with `example="<id>"` in its
  info string shows one request and its response.
- The documentation site renders a marker as a badge that links to the test, and an example
  block as a request and response card (`assets/docusaurus/src/remark/living-docs.mjs`). Each
  badge names the type of test: "e2e test" for a scenario of the suites under `tests/e2e/`,
  "integration test" for another test under `tests/`, and "unit test" for a test elsewhere. The
  check report has the same column. Prefer an end-to-end scenario as proof. Cite a unit or
  integration test only when no scenario proves the claim; the reader then sees that the claim
  is not proven on a running broker. The badge
  shows the verdict from `test-results/living-docs/status.json` when `just living-docs` ran before
  the site build. Put a marker after the punctuation of the sentence it proves, not in parentheses.
- `tools/livingdoc` gives each citation a verdict:

| Verdict | Meaning | What to do |
|---|---|---|
| passed | A test with this example passed. A shown exchange equals a recorded one. | Nothing |
| stale | The shown exchange equals no recorded one, or a value link yields another value. The report has a diff or the value that the test recorded. | Decide which side is right. See "Repair". |
| failed | A test with this example failed. | Fix the product or the test. Do not edit the page to hide it. |
| unbound | No test carries this example. | Bind an existing test, or remove the claim. |
| not run | The test was filtered out or skipped, usually because it needs Docker, Helm, or a browser. | Run `just living-docs -strict -browser` where those are available. |

### What an exchange block compares

The request line, the headers that the block shows, the status code, and both bodies.

- JSON compares by value; key order and layout are free.
- Timestamps compare by shape. UUIDs compare by identity pattern: the same UUID must appear in
  the same places, but its value is free.
- An ellipsis character `…` in a line matches any text at that place. Use it for a value that
  changes on each run and is not a UUID or timestamp: a token, a code, a signature, a port.
  Example: `"access_token": "…"` or `Location: https://agent.example.com/callback?code=…&state=af0`.
  The rest of the line must still match.
- A JSON object with the member `"…": "…"` shows only some members; the others are not compared.
  Without that member, the object must match completely. Arrays always compare completely.
- A form body (`a=1&b=2`) compares by parameter. Write one parameter on each line, in any order.

```http
POST /oauth2/token HTTP/1.1
Content-Type: application/x-www-form-urlencoded

grant_type=client_credentials
&client_id=550e8400-e29b-41d4-a716-446655440000
&client_secret=…

HTTP/1.1 200 OK

{
  "access_token": "…",
  "token_type": "Bearer",
  "…": "…"
}
```

### Values in prose

A sentence can state one value and have it checked. Write the value as a link:

```markdown
The answer is [`403`](assert:impersonation.rules.predicate-denies "response.status") with the error
[`access_denied`](assert:impersonation.rules.predicate-denies "response.body.error") and
[no `error_uri`](assert:impersonation.rules.predicate-denies "!('error_uri' in response.body)").
```

The link target is `assert:` and the example ID. The link title is a CEL expression. Use single
quotes for strings in the expression, or write the title in single quotes.

- The check passes when the expression yields the link text. Backticks in the text do not count.
- An expression that yields `true` passes with any text except `false`. Use this for a sentence
  such as "has no `error_uri`".
- `jwt(token)` returns the claims of a compact JWT, for example
  `jwt(response.body.access_token).sub`.
- The CEL string functions are available: `contains`, `startsWith`, `endsWith`, `split`,
  `replace`, `lowerAscii`, and the others of the CEL strings extension. Use them to cut the
  stated value out of a longer one, for example
  `response.headers.location.split('error=')[1].split('&')[0]`.
- Do not use `|`, `<`, `>`, `{`, or `}` in an expression. The site build or a table cell reads
  them as markup. Write `!(a == b)` or compare with `==`; a comparison such as "at most 15"
  cannot be a value link.

An expression reads one of two sources.

**A recorded exchange** (backend scenarios in `tests/e2e/` only): `request.method`,
`request.target`, `request.path`, `request.query`, `request.headers`, `request.body`, `response.status`,
`response.headers`, `response.body`. Header names are lower case. A JSON or form body is an
object; any other body is a string.

**A fact**: a named value that the test asserted, read as `facts.<name>`. Use a fact for a unit
or integration test, and for a value of a scenario that is not in an exchange. Record a fact by
wrapping the asserted value. The helper returns its argument:

```go
// Plain Go test, in a function that calls evidence.ForTest:
assert.Equal(t, "access_denied", evidence.Fact(t, "error", tokenErr.Code()))

// Ginkgo scenario with example(...). Add the helper to the suite package as in tests/e2e/:
Expect(fact("email", claims["email"])).To(Equal("user@example.com"))
```

Lint (`livingdoclint`) requires that the result of a fact goes straight into an assertion
(`Expect`, `Eventually`, or a testify `assert`/`require` call), that the name is a string literal
in the form `error_code`, and that a plain Go test that records a fact is bound. A fact in a
`t.Run` subtest belongs to the examples of the nearest parent test that calls
`evidence.ForTest`. A fact in a helper needs `t.Helper()` in that helper; it is recorded when a
bound test calls the helper and ignored otherwise.
In a Ginkgo suite, `fact(...)` fails a scenario that has no `example(...)`. Put a fact in a
shared helper only when every scenario that calls the helper carries an example.
A fact can be a string, a number, a boolean, a list, or an object; read a member with
`facts.<name>.<member>` or `facts.<name>[0]`.
A fact name has one value per test: two different values fail the test in a living-docs run. Do
not put a fact inside `Eventually` or another poll whose value changes between attempts. In
a table test, bind one case with `evidence.ForTest` or record the fact only for the case that the
page states; facts of unbound cases are ignored. The check report lists facts that no page reads.

To reach an asserted value, you can change the form of an assertion but not what it asserts.
Replace a matcher that hides the value with an equality on the value, and replace
`if got != want { t.Errorf(...) }` with `assert.Equal(t, want, evidence.Fact(t, "name", got))`.
Do not add an assertion only to record a fact, and never record a secret, token, or credential.

A link whose expression yields `true` passes with any text, so the text is not compared. Prefer
an expression that yields the stated value.

Which exchange an expression reads:

- When the page has an exchange block for the same example, the expression reads the exchange
  that the closest block matches.
- Without a block, the check passes when any exchange of the example yields the value. This is
  enough for a scenario with one request.
- For a scenario with several requests, add a condition: `<expression> where <condition>`. Every
  exchange that satisfies the condition must yield the value. `last` is true for the last
  exchange of a scenario: `response.body.error where last`,
  `response.status where request.path == '/oauth2/token'`. A condition selects among all
  exchanges of the example, also when the page has a block for it.

Write a value link on one line and without `]` in its text. The check fails on a link that it
cannot read.

Keep the example marker in the sentence. Use a value link for a value that a reader acts on:
a status, an error code, a claim, a header. Link a value only to a test that checks that value:
a response status does not prove what an audit record contains.

A reader takes a value in code font as checked. Link every code-font value that states an
outcome of an example. Leave these plain, because no test asserts them as an outcome:

- names: configuration keys, field, claim and header names, paths, file names;
- inputs: the cast, seeded data, and values that the test sends;
- generated values: UUIDs, timestamps, tokens, and messages that contain them.

When the test asserts less than the sentence states, for example only "not 200", do not link
the value. Soften the sentence, or report the gap. Do not strengthen a test to feed a page.

### Screens

A page can show a screen with a maintained screenshot from `tests/e2e/screenshots/`. The browser
suite produces these files. Use a relative image link, and put a marker for the scenario that
takes the screenshot next to it:

```markdown
![Consent screen with one mandatory permission set](../../tests/e2e/screenshots/consent_page_loaded.png)
```

### Check one page

`just living-docs` checks every page. To check one page while you write it, use your own
evidence directory so that parallel work does not collide. The suites start an embedded PostgreSQL
server: run `just postgres-prefetch` once first, and as `root` set `TEST_POSTGRES_RUN_AS` to a
non-root account. A test that cannot start PostgreSQL fails; it is never "not run".

```bash
EV=$(mktemp -d)
LIVING_DOCS_EVIDENCE_DIR=$EV ginkgo --succinct --procs=2 --label-filter='/^example:<page-slug>\./ && !docker' ./tests/e2e/
go run ./tools/livingdoc -evidence $EV docs/specification/<page-slug>.md
```

Use `./tests/e2e/extproc/` for the ExtProc suite. For plain Go tests, run
`LIVING_DOCS_EVIDENCE_DIR=$EV go test <package> -run '<TestName>'`. The recorded exchanges and
facts are the JSON files in `$EV`.

- Start with an empty directory after you edit a plain Go test. The file name of a record
  contains the line of `evidence.ForTest`, so an old record stays beside the new one.
- Two `ginkgo` runs on the same package at the same time overwrite each other's test binary.
  Run them one after the other.
- Change one linked value on a copy of the page and check the copy. The check must report it
  as stale. A link that still passes compares nothing.
- Run `just lint` after you add a fact. It builds the `livingdoclint` rules `fact-asserted`,
  `fact-name`, and `fact-bound` into the linter.

## Authority of sources

| Source | Authority |
|---|---|
| Acceptance scenarios and recorded evidence | What the broker does |
| `specs/*/spec.md`, accepted ADRs | Intent, reasons, and words that stakeholders agreed |
| `ARCHITECTURE.md` glossary | Vocabulary. Use its terms and no synonyms. |
| `api/*/openapi.yaml` | Contract |

Specs are deltas. Read every spec that touches the capability in directory order; a later spec
overrides an earlier one. When sources disagree, report the disagreement to the user. Do not
average it away in prose.

## Write a page

1. Find the capability in `specs/capability-map.md`. It lists the specs to read and the parts of
   them that later specs replaced. If the capability is new, name it as a job of a person or
   system, not as an endpoint or a feature number, and add it to the map.
   Read the specs, ADRs, contracts, and scenarios for it.
2. Select key examples. A page needs the few examples that let a reader predict the rest. It is
   not a list of every scenario. Leave edge-case matrices in the tests.
3. For each example, find the one test that proves it and bind it. Do not write a new test only
   to feed a page; a missing scenario is a gap under Constitution Principle XIII and belongs in a
   spec. Do not change what a test does.
4. Record evidence as described in "Check one page" and read the recorded exchanges.
5. Write the page for a reader who knows the domain but not the code: cast, situation, action,
   observable result, and the reason for the rule. Give state that HTTP does not show, such as
   seeded data, in prose.
6. Copy exchanges from the evidence. Replace generated UUIDs and timestamps with stable synthetic
   values. Keep equal UUIDs equal. Show only headers that matter to the reader.
7. Put an inline marker after each claim that a scenario proves. A sentence without a marker or
   a block is commentary; do not state untested behavior as fact.
8. Check the page until every citation is passed or, where Docker, Helm, or a browser is
   missing, not run.

Follow `.agents/skills/simple-english/SKILL.md` for the prose. Use synthetic identities only.
Never put a credential in a page; the recorder redacts `Authorization` and cookie headers, but
bodies are recorded as sent.

## Repair

For a stale exchange, read the diff and find the change that caused it.

- The behavior changed on purpose (a spec or ADR says so): update the block and every sentence
  that depends on it.
- The behavior changed by accident: the page found a regression. Report it. Do not edit the page.
- Only the scenario changed and no longer performs the exchange: bind the example to the scenario
  that does, or restore the exchange.

For a stale value, the report shows the value that the test recorded. Apply the same three
cases. A message that an expression is invalid, or that nothing satisfies a condition, means the
link is wrong, not the product.

The report lists "Facts no page reads". Link the value in a sentence, or remove the fact from
the test.

When a pull request changes behavior that a page describes, update the page in the same pull
request. CI runs the check with Docker, Helm, and a browser as the job "Living
specification"; its job summary shows the report with the diff of each stale exchange.

## Review a page

List each factual sentence that has neither a marker nor an exchange block and that a reader
would take as a guarantee. Offer to bind it or to soften it. List also each code-font value that
states an outcome and has no value link, and each link whose expression yields only `true`. This
review is advice; it does not replace the check.
