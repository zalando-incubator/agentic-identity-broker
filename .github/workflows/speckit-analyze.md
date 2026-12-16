---
name: Spec Kit Analyze
description: Analyze feature artifacts without permission to push changes.
intent: Identify design inconsistencies before implementation without modifying the design.
on:
  workflow_call:
    inputs:
      # One of four agent job slots, so up to four pull requests run this workflow at the same time.
      slot:
        type: number
        default: 0
      phase:
        type: string
        required: true
      pr:
        type: number
        required: true
concurrency:
  job-discriminator: ${{ inputs.slot }}
imports:
  - shared/speckit-common.md
  - shared/speckit-phase-instructions.md
timeout-minutes: 40
permissions:
  contents: read
  issues: read
  pull-requests: read
safe-outputs:
  # Every Spec Kit comment comes from this App, so the pipeline acts under one identity.
  github-app:
    client-id: ${{ vars.AGENTIC_WORKFLOWS_APP_CLIENT_ID }}
    private-key: ${{ secrets.AGENTIC_WORKFLOWS_APP_PRIVATE_KEY }}
    owner: ${{ github.repository_owner }}
    repositories: ["${{ github.repository }}"]
  report-failure-as-issue:
    - "!report_incomplete"
  threat-detection:
    continue-on-error: false
  add-comment:
    target: ${{ inputs.pr }}
    discussions: false
    max: 1
---

Require `context.phase` to be `analyze` or `reanalyze`. Do not edit tracked
files or request branch updates. This worker has no push safe output.
