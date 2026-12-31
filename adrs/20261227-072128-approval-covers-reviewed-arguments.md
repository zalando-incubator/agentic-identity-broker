# A Stored Approval Covers Only Reviewed Arguments

**Status**: Accepted
**Date**: 2026-12-27
**Extends**: [035-shared-tool-pattern-matching](035-shared-tool-pattern-matching.md), [036-extproc-approval-cache-and-gate](036-extproc-approval-cache-and-gate.md)

## Context

A user approves one tool call for one use, for a session, or permanently. The user can permit any value for an argument. ExtProc then compares later calls with the tool name and the `params_pattern` of the approval. It compared only the constrained arguments and ignored all others.

An MCP server can change a tool after the approval. If the server adds an argument, for example `path`, the agent can send it. The approval of `search(query)` then also covered `search(query, path)`, which no person reviewed. This also applied to an approval of the exact request. The user cannot see this, because the approval page shows only the arguments of the reviewed call.

[Tool approvals keyed on the name](https://arcanada.ai/en/blog/tool-approvals-keyed-on-the-name-2026-12-19) (arXiv:2612.25397) describes this problem for hosts that remember approvals. Its remedy is to keep the approved input with the approval and to compare each call with it.

## Decision

1. An approval covers a call only if each top-level argument name of the call is a reviewed argument name. The rule applies to `once`, `session`, and `permanent` approvals. An absent reviewed argument does not prevent a match if `params_pattern` does not constrain it.
2. The broker sends `reviewed_argument_names` in each approval sync summary. It derives the names from the stored arguments of the approval, thus the rule applies to existing approvals and needs no migration. The member contains no values. The End-User API moves to 3.4.0.
3. ExtProc compares the names. The rule is in the approval cache of ExtProc and not in the package `toolpattern` of 035-shared-tool-pattern-matching. That package owns the grammar that the broker and ExtProc share, and the broker never matches a call with a stored approval. The pattern grammar does not change. If the member is absent, ExtProc uses only the names in `params_pattern`.
4. A call that no approval covers goes through the usual path: the policy, the assessment if it is enabled, and a pending approval.
5. A permanent denial continues to apply to each call of the tool.

## Consequences

- A new argument needs a new decision of a person. A call that uses an optional argument for the first time also needs one.
- Upgrade the broker before ExtProc. With an older broker, approvals that permit any value ask the user again.
- These changes of a tool do not change the argument names, thus an approval continues to apply:
  - The server changes the description, the effect, or the output of the tool.
  - The server accepts more values for an argument, or new members in an object value, and the user permitted any value for that argument. An argument with an exact value has no such gap.
  - Another server has a tool with the same name. An approval has no server identity.
- To close these gaps, an approval must store the server identity and a digest of the tool definition. That needs a database migration, a change of the approval creation request, and tool definitions in each ExtProc mode. It is a separate decision.
