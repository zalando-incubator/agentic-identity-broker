const { execFileSync } = require("node:child_process");
const { createHash } = require("node:crypto");
const fs = require("node:fs");
const path = require("node:path");

const phases = ["clarify", "plan", "tasks", "analyze", "remediate", "reanalyze", "implement", "remediate-review", "apply-review"];
const reviewPhases = ["remediate-review", "apply-review"];
const codePhases = ["implement", ...reviewPhases];
const commands = ["specify", "clarify", "plan", "implement", "architecture-review"];
const reviewCommands = ["clarify", "plan"];
const documents = ["spec.md", "plan.md", "tasks.md"];
const marker = "## Spec Kit result";
const directory = "/tmp/gh-aw/speckit";
const approvalKinds = { api: "API", adr: "ADR", decision: "Decision" };
const approvalMarker = /^<!-- speckit-approval: (\{.*\}) -->$/m;
const clarificationMarker = /^<!-- speckit-clarification: (\{.*\}) -->$/m;
const maxClarifications = 5;
// Safe outputs strip HTML comments from agent comments, so the review state travels in a visible JSON block.
const reviewMarker = "## Architecture review result";
const proposalMarker = /^<!-- speckit-proposal: (\{.*\}) -->$/m;
const applyBox = "**Apply the selected items**";
const statusMarker = "<!-- speckit-status -->";
const commitNotice = /^Commit pushed: \[`([0-9a-f]{7,40})`\]\((https:\/\/github\.com\/\S+?\/commit\/[0-9a-f]{40})\)/;
const blocking = ["CRITICAL", "HIGH"];
const pipeline = ["route", "specify", "clarify", "clarified", "plan", "tasks", "planreview", "analyze", "remediate", "reanalyze",
  "implement", "verify", "approvals", "review", "reviewed", "fix", "verified", "apply", "rereview", "proposals", "tests", "continue"];
const reviewJobs = ["planreview", "review", "reviewed", "fix", "verified", "apply", "rereview", "proposals"];
// The pipeline owns this block of the PR description. The markers keep their first name for existing PRs.
const sectionMarkers = ["<!-- speckit-stage -->", "<!-- /speckit-stage -->"];
const planning = ["plan", "tasks", "analyze", "remediate", "reanalyze"];
const labels = {
  clarify: "Clarify", plan: "Plan", tasks: "Tasks", analyze: "Analyze", remediate: "Remediate",
  reanalyze: "Reanalyze", implement: "Implement", "remediate-review": "Fix", "apply-review": "Apply",
};
const running = {
  clarify: "Clarifying the specification", plan: "Planning", implement: "Implementing",
  review: "Reviewing the architecture", planreview: "Reviewing the plan's architecture",
  apply: "Applying the approved remediation",
};
const reviewDimensions = ["ubiquitous-language", "hexagonal-compliance", "adr-compliance", "data-authority",
  "coupling-cohesion", "otel-parity", "e2e-test-quality", "maintainability", "behavioral-probe"];
const reviewSeverities = { RED: "🔴", YELLOW: "🟡", GREEN: "🟢" };
const reviewRecommendations = { APPROVE: "✅", DISCUSS: "🟡", "REQUEST CHANGES": "🔴" };
const reviewBuckets = ["auto", "proposed", "question", "note"];
const maxReviewItems = 7;
const maxRepairs = 3;
// An implementation runs in chunks of tasks.md phases, each pushed on its own, so a late failure loses one chunk.
const maxChunks = 15;
const maxChunkTasks = 20;
const chunkMinutes = 120;
const taskLine = /^\s*-\s+\[([ xX])\]\s+([A-Z]{1,2}\d+[a-z]?)\b/;
const testsWorkflow = ".github/workflows/container-tests.yml";
const pipelineWorkflow = ".github/workflows/speckit-assisted.yml";
// The phase workflows push only to pull requests whose title starts with titlePrefix.
const titlePrefix = "[spec-driven] ";
const legacyTitlePrefix = "[Spec Kit] ";
const readRetryDelays = [1000, 4000, 9000];
const retryingReads = Symbol.for("agentic-identity-broker.retryReads");

function readRequest(options) {
  if (options.method === "GET") return true;
  return options.method === "POST" && options.url === "/graphql" && !/^\s*mutation\b/.test(options.query || "");
}

// One transient GitHub outage would otherwise fail a run, and after an agent phase it discards paid-for work.
// Writes are never retried: a 5xx does not prove that GitHub did not apply them.
function retryReads(github) {
  if (github[retryingReads]) return;
  github[retryingReads] = true;
  github.hook.wrap("request", async (request, options) => {
    for (let attempt = 0; ; attempt++) {
      try {
        return await request(options);
      } catch (error) {
        if (!readRequest(options) || !(error.status >= 500) || attempt >= readRetryDelays.length) throw error;
        await new Promise((resolve) => setTimeout(resolve, readRetryDelays[attempt]));
      }
    }
  });
}

function artifactHashes(files) {
  return Object.fromEntries(Object.entries(files).map(([name, content]) => [
    name, createHash("sha256").update(name.endsWith("/tasks.md")
      ? content.replace(/^(\s*-\s+)\[[xX ]\](\s+T\d+\b)/gm, "$1[ ]$2")
      : content).digest("hex"),
  ]));
}

function taskStates(text) {
  const states = new Map();
  for (const line of (text || "").split("\n")) {
    const match = line.match(taskLine);
    if (match) states.set(match[2], match[1] !== " ");
  }
  return states;
}

// A chunk takes the open tasks of the first sections in file order: whole `##` phases, or the `###` sub-phases of a
// phase that has them. It adds sections while they fit within maxChunkTasks and splits a larger first section.
function nextChunk(text) {
  const sections = [];
  let phase = null;
  let section = null;
  for (const line of (text || "").split("\n")) {
    const heading = line.match(/^(##|###)\s+(.+?)\s*$/);
    if (heading) {
      if (heading[1] === "##") phase = heading[2];
      section = { title: heading[1] === "##" ? phase : `${phase} › ${heading[2]}`, open: [], all: 0 };
      sections.push(section);
      continue;
    }
    const task = line.match(taskLine);
    if (!task) continue;
    if (!section) {
      section = { title: "Tasks", open: [], all: 0 };
      sections.push(section);
    }
    section.all++;
    if (task[1] === " ") section.open.push(task[2]);
  }
  if (!sections.some((entry) => entry.all)) return null;
  const pending = sections.filter((entry) => entry.open.length);
  const phases = [];
  const tasks = [];
  for (const entry of pending) {
    if (tasks.length && tasks.length + entry.open.length > maxChunkTasks) break;
    phases.push(entry.title);
    tasks.push(...entry.open.slice(0, maxChunkTasks));
    if (tasks.length >= maxChunkTasks) break;
  }
  const chosen = new Set(tasks);
  const later = pending.flatMap((entry) => entry.open).filter((id) => !chosen.has(id));
  return { phases, tasks, later };
}

function featurePath(value) {
  if (typeof value !== "string" || !/^specs\/[a-zA-Z0-9][a-zA-Z0-9-]*$/.test(value)) {
    throw new Error("Invalid Spec Kit feature directory");
  }
  return value;
}

function validateResult(result) {
  featurePath(result.feature);
  if (!phases.includes(result.phase) || !["complete", "waiting", "blocked", "partial"].includes(result.status) ||
      !/^\d+\/\d+$/.test(result.run) || !result.files || typeof result.files !== "object") {
    throw new Error("Invalid Spec Kit result");
  }
  if (result.chunk !== undefined && (result.phase !== "implement" || result.repair !== undefined ||
      !Number.isSafeInteger(result.chunk) || result.chunk < 1 || result.chunk > maxChunks)) {
    throw new Error("Invalid implementation chunk");
  }
  if (result.status === "partial" && result.chunk === undefined) throw new Error("Only an implementation chunk is partial");
  for (const [name, hash] of Object.entries(result.files)) {
    if (!documents.some((doc) => name === `${result.feature}/${doc}`) || !/^[a-f0-9]{64}$/.test(hash)) {
      throw new Error("Invalid result file hash");
    }
  }
  if (!Array.isArray(result.findings) || result.findings.length > 50) throw new Error("Invalid findings");
  for (const finding of result.findings) {
    if (!["CRITICAL", "HIGH", "MEDIUM", "LOW"].includes(finding.severity) ||
        !["summary", "location", "recommendation"].every((key) => typeof finding[key] === "string" && finding[key].trim())) {
      throw new Error("Invalid analysis finding");
    }
  }
  if (!Array.isArray(result.questions) || result.questions.length > 5 ||
      result.questions.some((question) => typeof question !== "string" || !question.trim()) ||
      (result.status === "waiting" && !result.questions.length) ||
      (result.phase === "clarify" && result.status === "complete" && result.questions.length)) {
    throw new Error("Invalid clarification questions");
  }
  if (result.answer_id !== undefined && (!Number.isSafeInteger(result.answer_id) || result.answer_id < 0)) {
    throw new Error("Invalid clarification answer ID");
  }
  if (result.approvals !== undefined) {
    if (!["analyze", "reanalyze"].includes(result.phase) || !Array.isArray(result.approvals) ||
        result.approvals.length > 25) {
      throw new Error("Invalid approval items");
    }
    for (const item of result.approvals) {
      if (!Object.hasOwn(approvalKinds, item?.kind) || typeof item.title !== "string" || !item.title.trim() ||
          item.title.length > 300 || /[\r\n]/.test(item.title)) {
        throw new Error("Invalid approval item");
      }
      approvalLocation(item.location);
    }
  }
  if (result.clarifications !== undefined) {
    if (result.phase !== "clarify" || !Array.isArray(result.clarifications) ||
        result.clarifications.length > maxClarifications ||
        (!["complete", "blocked"].includes(result.status) && result.clarifications.length)) {
      throw new Error("Invalid clarifications");
    }
    for (const item of result.clarifications) {
      if (!reviewText(item?.question, 300) || !reviewText(item.answer, 300) || !Array.isArray(item.alternatives) ||
          !item.alternatives.length || item.alternatives.length > 4 ||
          item.alternatives.some((alternative) => !reviewText(alternative?.option, 200))) {
        throw new Error("Invalid clarification");
      }
      for (const entry of [item, ...item.alternatives]) approvalLocation(entry.location);
    }
  }
  if (result.repair !== undefined && (result.phase !== "implement" || !Number.isSafeInteger(result.repair) ||
      result.repair < 1 || result.repair > maxRepairs)) {
    throw new Error("Invalid repair round");
  }
  if (result.review !== undefined && (result.phase !== "remediate" || !Number.isSafeInteger(result.review) ||
      result.review <= 0)) {
    throw new Error("Invalid remediated review ID");
  }
  if (result.next_step !== undefined &&
      (typeof result.next_step !== "string" || !result.next_step.trim() || result.next_step.length > 1500)) {
    throw new Error("Invalid next step");
  }
  if (result.summary !== undefined && (typeof result.summary !== "string" || !result.summary.trim() ||
      result.summary.length > 200 || /[\r\n\u2028\u2029]/.test(result.summary))) {
    throw new Error("Invalid summary");
  }
  return result;
}

// A maintainer reviews the first specification before any planning. Once a plan exists, a completed
// clarification refreshes the plan, tasks, and analysis without another command, unless it answered
// questions itself: those answers wait for the maintainer's 👍.
function continuesToPlan(result) {
  return result.phase === "clarify" && result.status === "complete" && Boolean(result.files[`${result.feature}/plan.md`]) &&
    !result.clarifications?.length;
}

function approvalLocation(location) {
  const match = typeof location === "string" &&
    location.match(/^([A-Za-z0-9][A-Za-z0-9._/-]*):([1-9]\d*)(?:-([1-9]\d*))?$/);
  const start = match && Number(match[2]);
  const end = match && Number(match[3] || match[2]);
  if (!match || end < start || match[1].split("/").some((part) => [".", "..", ""].includes(part))) {
    throw new Error(`Invalid approval item location: ${String(location).slice(0, 200)}`);
  }
  return { path: match[1], start, end };
}

// The pipeline opens its PRs and posts its comments as the Agentic Workflows App's bot. Only an App's own bot has
// a [bot] login, so any other App stays untrusted. The login identifies it because the single-comment endpoint
// omits performed_via_github_app. github-actions[bot] authored PRs and comments created before the switch.
// The repository names its own App, so a fork trusts the fork's App and not this repository's.
function pipelineApp() {
  const slug = process.env.AGENTIC_WORKFLOWS_APP_SLUG;
  if (!/^[a-z0-9][a-z0-9-]*$/.test(slug || "")) {
    throw new Error("Set the AGENTIC_WORKFLOWS_APP_SLUG Actions variable to the Agentic Workflows App's slug");
  }
  return `${slug}[bot]`;
}

function pipelineBot(user) {
  return [pipelineApp(), "github-actions[bot]"].includes(user?.login) && user?.type === "Bot";
}

function parseCommand(body) {
  const match = typeof body === "string" && body.match(/^\/(?:speckit-([a-z]+)|(architecture-review))(?=\s|$)([\s\S]*)$/);
  return match ? { phase: match[1] || match[2], argument: match[3].trim() } : null;
}

function commandName(phase) {
  return phase === "architecture-review" ? "/architecture-review" : `/speckit-${phase}`;
}

// A misspelled command is usually a supported one with a suffix or one or two typos, such as /speckit-planned.
function closestCommand(name) {
  const distance = (a, b) => {
    let previous = Array.from({ length: b.length + 1 }, (_, index) => index);
    for (let i = 1; i <= a.length; i++) {
      const row = [i];
      for (let j = 1; j <= b.length; j++) {
        row[j] = Math.min(previous[j] + 1, row[j - 1] + 1, previous[j - 1] + (a[i - 1] === b[j - 1] ? 0 : 1));
      }
      previous = row;
    }
    return previous[b.length];
  };
  return commands.find((candidate) => name.startsWith(candidate)) ??
    commands.find((candidate) => distance(name, candidate) <= 2);
}

function parseResult(comment) {
  const body = comment.body || "";
  const issue = comment.issue_url?.match(/^https:\/\/api\.github\.com\/repos\/([^/]+)\/([^/]+)\/issues\/\d+$/);
  const sections = body.split(marker);
  if (!pipelineBot(comment.user) || !issue || body.split("<!-- gh-aw-workflow-call-id:").length !== 2 ||
      sections.length > 2) return null;
  const footer = body.match(/^<!-- gh-aw-workflow-call-id: ([^/\s]+)\/([^/\s]+)\/(speckit-(?:phase|plan|analyze|implement|remediate-review|apply-review)) -->$/m);
  if (!footer || footer[1] !== issue[1] || footer[2] !== issue[2]) return null;
  const blocks = [...sections[sections.length - 1].matchAll(/^```json\n([\s\S]*?)\n```$/gm)];
  if (blocks.length !== 1) return null;
  let result;
  try {
    result = validateResult(JSON.parse(blocks[0][1]));
  } catch {
    return null;
  }
  const workflow = ["clarify", "tasks", "remediate"].includes(result.phase) ? "speckit-phase" :
    result.phase === "reanalyze" ? "speckit-analyze" : `speckit-${result.phase}`;
  return footer[3] === workflow ? result : null;
}

function requireUnchanged(result, required, hashes) {
  for (const name of required) {
    const file = `${result.feature}/${name}`;
    if (!hashes[file] || result.files[file] !== hashes[file]) throw new Error(`${file} changed after ${result.phase}`);
  }
}

function requireResult(result, required, hashes, { clean = false, run } = {}) {
  if (!result) throw new Error("Required Spec Kit result is missing (clarification or previous phase)");
  if (result.status !== "complete") throw new Error(`Spec Kit ${result.phase} is ${result.status}`);
  if (run && result.run.split("/")[0] !== run.split("/")[0]) throw new Error("Previous phase result belongs to a different run");
  requireUnchanged(result, required, hashes);
  if (clean && result.findings.some((finding) => ["CRITICAL", "HIGH"].includes(finding.severity))) {
    throw new Error("Unresolved CRITICAL/HIGH findings block implementation");
  }
}

// Implementation ticks and adds tasks, so tasks.md is only held to the reanalysis until it starts.
function reviewedDocuments(entries, reanalysis) {
  const started = entries.some((entry) => entry.result.phase === "implement" && entry.comment.id > reanalysis.comment.id);
  return started ? ["spec.md", "plan.md"] : documents;
}

// Later phases (plan, remediate) may revise the specification and record its hash,
// so the specification is compared with the latest result rather than the clarification.
function requireSpecification(entries, hashes) {
  const clarified = latest(entries, ["clarify"])?.result;
  requireResult(clarified, [], hashes);
  requireUnchanged(latest(entries, phases).result, ["spec.md"], hashes);
  return clarified;
}

async function maintainer(github, repo, login) {
  const { data } = await github.rest.repos.getCollaboratorPermissionLevel({ ...repo, username: login });
  return ["admin", "maintain", "write"].includes(data.permission);
}

async function maintainerCommand(github, repo, id, number, phase) {
  const { data } = await github.rest.issues.getComment({ ...repo, comment_id: id });
  const command = parseCommand(data.body);
  if (!data.issue_url?.endsWith(`/issues/${number}`) || data.user?.type !== "User" ||
      command?.phase !== phase || !await maintainer(github, repo, data.user.login)) {
    throw new Error("Comment is not an eligible maintainer command");
  }
  return { id: data.id, author: data.user.login, argument: command.argument };
}

async function reviewCommand(github, repo, id, pr, phase) {
  const { data: review } = await github.rest.pulls.getReview({ ...repo, pull_number: pr, review_id: id });
  const command = parseCommand(review.body);
  if (!review.pull_request_url?.endsWith(`/pulls/${pr}`) || review.user?.type !== "User" ||
      command?.phase !== phase || !await maintainer(github, repo, review.user.login)) {
    throw new Error("Review is not an eligible maintainer review command");
  }
  const all = await github.paginate(github.rest.pulls.listReviewComments, { ...repo, pull_number: pr, per_page: 100 });
  const submitted = Date.parse(review.submitted_at);
  const comments = all.filter((entry) => entry.pull_request_review_id === review.id).sort((a, b) => a.id - b.id);
  return {
    id: review.id, author: review.user.login, argument: command.argument,
    comments: comments.map((entry) => {
      const root = entry.in_reply_to_id;
      const context = root ? all.filter((other) => other.pull_request_review_id !== review.id && other.id < entry.id &&
        (other.id === root || other.in_reply_to_id === root)).sort((a, b) => a.id - b.id) : [];
      if (context.some((other) => Date.parse(other.updated_at) > submitted)) {
        throw new Error("Review thread context changed after the review was submitted");
      }
      return {
        path: entry.path, line: entry.line ?? entry.original_line,
        start_line: entry.start_line ?? entry.original_start_line ?? null, body: entry.body,
        context: context.map((other) => ({ author: other.user?.login, body: other.body })),
      };
    }),
  };
}

function managedPR(pr, repo, state = "open") {
  const relatedPrefix = `Related issue: https://github.com/${repo.owner}/${repo.repo}/issues/`;
  const related = (pr.body || "").split(/\r?\n/).find((line) => line.startsWith(relatedPrefix));
  const issue = pr.body?.match(/<!-- speckit-issue: (\d+) -->/) ||
    related?.slice(relatedPrefix.length).match(/^(\d+)$/);
  return pr.state === state && pr.draft && issue && pipelineBot(pr.user) &&
    pr.head.repo?.full_name === `${repo.owner}/${repo.repo}` &&
    pr.base.repo?.full_name === `${repo.owner}/${repo.repo}` &&
    pr.head.ref === `speckit/issue-${issue[1]}` ? Number(issue[1]) : 0;
}

async function readBlob(github, repo, ref, name, optional = false) {
  let data;
  try {
    ({ data } = await github.rest.repos.getContent({ ...repo, ref, path: name }));
  } catch (error) {
    if (optional && error.status === 404) return null;
    throw error;
  }
  if (data.type !== "file" || data.encoding !== "base64" || data.target) {
    throw new Error(`Expected a regular file: ${name}`);
  }
  return { text: Buffer.from(data.content, "base64").toString("utf8"), sha: data.sha };
}

async function readFile(github, repo, ref, name, optional = false) {
  return (await readBlob(github, repo, ref, name, optional))?.text ?? null;
}

// The feature directory's tree SHA covers every pre-implementation artifact; files outside it are
// pinned individually, so an approval never outlives a change to what the maintainer reviewed.
async function fingerprint(github, repo, ref, feature, external) {
  const { data: entries } = await github.rest.repos.getContent({ ...repo, ref, path: path.posix.dirname(feature) });
  const directory = Array.isArray(entries) && entries.find((entry) => entry.path === feature && entry.type === "dir");
  if (!directory?.sha) throw new Error(`Feature directory is missing: ${feature}`);
  const files = {};
  for (const name of [...new Set(external)].sort()) files[name] = (await readBlob(github, repo, ref, name)).sha;
  return { tree: directory.sha, files };
}

async function artifacts(github, repo, pr) {
  const body = pr.body || "";
  const markers = body.split("<!-- speckit-feature:").length - 1;
  if (markers > 1) throw new Error("Multiple Spec Kit feature markers");
  let selected;
  if (markers) {
    selected = body.match(/<!-- speckit-feature: ([^\r\n]*?) -->/)?.[1] ?? "";
  } else {
    const prefix = `Specification: https://github.com/${repo.owner}/${repo.repo}/blob/${pr.head.ref}/`;
    const links = body.split(/\r?\n/).filter((line) => line.startsWith(prefix));
    if (links.length > 1) throw new Error("Multiple Spec Kit specification links");
    if (links.length) {
      const target = links[0].slice(prefix.length);
      if (!target.endsWith("/spec.md")) throw new Error("Invalid Spec Kit specification link");
      selected = target.slice(0, -"/spec.md".length);
    }
  }
  if (selected === undefined) {
    const state = JSON.parse(await readFile(github, repo, pr.head.sha, ".specify/feature.json"));
    selected = state.feature_directory;
  }
  const feature = featurePath(selected);
  const files = {};
  for (const name of documents) {
    const content = await readFile(github, repo, pr.head.sha, `${feature}/${name}`, name !== "spec.md");
    if (content !== null) files[`${feature}/${name}`] = content;
  }
  return { feature, files, hashes: artifactHashes(files) };
}

async function reports(github, repo, number) {
  const comments = await github.paginate(github.rest.issues.listComments, { ...repo, issue_number: number, per_page: 100 });
  return comments.map((comment) => ({ comment, result: parseResult(comment) })).filter((entry) => entry.result);
}

function latest(entries, allowed) {
  return entries.filter(({ result }) => allowed.includes(result.phase)).sort((a, b) => b.comment.id - a.comment.id)[0];
}

async function failedJobs(github, repo, id) {
  const jobs = await github.paginate(github.rest.actions.listJobsForWorkflowRun,
    { ...repo, run_id: id, filter: "latest", per_page: 100 });
  return jobs.filter((job) => job.conclusion === "failure").map((job) => ({
    name: job.name, url: job.html_url,
    steps: (job.steps || []).filter((step) => step.conclusion === "failure").map((step) => step.name),
  }));
}

// The container tests run the pushed code in the PR branch's own context, without privileges or secrets;
// this pipeline only reads their outcome and test reports as data.
async function testRun(github, repo, pr, id) {
  const { data: run } = await github.rest.actions.getWorkflowRun({ ...repo, run_id: id });
  if (run.path?.split("@")[0] !== testsWorkflow || run.event !== "workflow_dispatch" ||
      run.head_branch !== pr.head.ref || run.head_sha !== pr.head.sha ||
      run.head_repository?.full_name !== `${repo.owner}/${repo.repo}`) return null;
  return run;
}

async function testFailure(github, repo, pr, id) {
  const run = await testRun(github, repo, pr, id);
  if (run?.conclusion !== "failure") return null;
  return { run: run.id, url: run.html_url, head: run.head_sha, jobs: await failedJobs(github, repo, run.id) };
}

// Green tests end the sequence only once an architecture review has followed the latest reviewed code change:
// the implementation, a review fix, or an applied proposal. Repairs of test failures start no review.
function reviewedImplementation(entries, comments) {
  const [changed] = entries.filter(({ result }) => codePhases.includes(result.phase) && !result.repair)
    .sort((a, b) => b.comment.id - a.comment.id);
  return Boolean(changed) && comments.some((comment) => comment.id > changed.comment.id && parseReview(comment));
}

// The REST API cannot change a pull request's draft state.
async function markReady(github, pr) {
  await github.graphql(
    "mutation($id: ID!) { markPullRequestReadyForReview(input: {pullRequestId: $id}) { pullRequest { isDraft } } }",
    { id: pr.node_id },
  );
}

// A repair answers the container tests only on the commit that the latest code phase (implementation, review fix, or
// applied proposal) pushed, and only after that phase completed. The latest implementation without a
// repair round is the one a maintainer started, so every /speckit-implement allows maxRepairs more repairs.
async function repairs(github, repo, pr, entries, comments) {
  const runs = entries.filter(({ result }) => result.phase === "implement").sort((a, b) => b.comment.id - a.comment.id);
  const last = latest(entries, phases);
  const base = startedImplementation(entries);
  if (!base || !codePhases.includes(last.result.phase) || last.result.status !== "complete") return null;
  if (!pushedHead(comments, repo, pr, last) || !await startedByMaintainer(github, repo, base)) return null;
  return { round: runs.filter(({ result, comment }) => result.repair && comment.id > base.comment.id).length + 1 };
}

// The latest implementation that a maintainer's command started, rather than a repair or a later chunk.
function startedImplementation(entries) {
  return entries.filter(({ result }) => result.phase === "implement" && !result.repair && !(result.chunk > 1))
    .sort((a, b) => b.comment.id - a.comment.id)[0];
}

// The run of the entry pushed the commit that the pull request ends at.
function pushedHead(comments, repo, pr, entry) {
  const pushed = agentComments(comments, repo, runOf(entry.result))
    .filter((notice) => notice.id < entry.comment.id).sort((a, b) => b.id - a.id)
    .map((notice) => (notice.body || "").match(commitNotice)).find(Boolean);
  return pushed?.[2] === `https://github.com/${repo.owner}/${repo.repo}/commit/${pr.head.sha}`;
}

async function startedByMaintainer(github, repo, base) {
  const { data: started } = await github.rest.actions.getWorkflowRun({ ...repo, run_id: Number(runOf(base.result)) });
  return Boolean(started.triggering_actor?.login) && await maintainer(github, repo, started.triggering_actor.login);
}

// The next chunk continues only the latest result, a pushed partial implementation, for the maintainer who started it.
async function continuation(github, repo, pr, entries, comments) {
  const last = latest(entries, phases);
  if (last?.result.phase !== "implement" || last.result.status !== "partial" || last.result.chunk >= maxChunks) return null;
  if (!pushedHead(comments, repo, pr, last)) return null;
  const base = startedImplementation(entries);
  if (!base || !await startedByMaintainer(github, repo, base)) return null;
  return { after: last.comment.id, chunk: last.result.chunk + 1 };
}

// The next chunk starts as a new pipeline run that waits in this pull request's queue until this run ends.
async function chunkTarget({ github, context, pr: number }) {
  retryReads(github);
  const state = await pullRequestState(github, context.repo, Number(number));
  const next = state && await continuation(github, context.repo, state.pr, state.entries, state.comments);
  return next ? { pr: state.pr.number, ...next } : null;
}

async function dispatchChunk({ github, context, target }) {
  retryReads(github);
  await github.rest.actions.createWorkflowDispatch({
    ...context.repo, workflow_id: path.posix.basename(pipelineWorkflow), ref: context.payload.repository.default_branch,
    inputs: { pr: String(target.pr), after: String(target.after) },
  });
}

async function routeChunk(github, repo, inputs) {
  const number = Number(inputs?.pr);
  if (!Number.isSafeInteger(number) || number <= 0) return { action: "noop" };
  const { data: pr } = await github.rest.pulls.get({ ...repo, pull_number: number });
  const issue = managedPR(pr, repo);
  if (!issue) return { action: "noop" };
  const comments = await github.paginate(github.rest.issues.listComments, { ...repo, issue_number: number, per_page: 100 });
  const entries = comments.map((comment) => ({ comment, result: parseResult(comment) })).filter((entry) => entry.result);
  const next = await continuation(github, repo, pr, entries, comments);
  if (!next || next.after !== Number(inputs.after)) return { action: "noop" };
  try {
    await implementationGate(github, repo, pr, entries);
  } catch (error) {
    error.pr = number;
    throw error;
  }
  return { action: "implement", issue, pr: number, comment: 0, continuation: next.after, chunk: next.chunk };
}

// The container tests validate exactly the commits a repair could answer, so they start under the same rule.
async function testTarget({ github, context, pr: number }) {
  retryReads(github);
  const state = await pullRequestState(github, context.repo, Number(number));
  if (!state || !await repairs(github, context.repo, state.pr, state.entries, state.comments)) return null;
  return { pr: state.pr.number, branch: state.pr.head.ref, head: state.pr.head.sha };
}

// The dispatched run uses the PR branch's copy of the workflow, so a branch created before it existed cannot run it.
async function dispatchTests({ github, context, target }) {
  retryReads(github);
  try {
    await github.rest.actions.createWorkflowDispatch({
      ...context.repo, workflow_id: path.posix.basename(testsWorkflow), ref: target.branch, inputs: { pr: String(target.pr) },
    });
  } catch (error) {
    throw new Error(`Container tests could not start on \`${target.branch}\`: ${error.message}. ` +
      `If the branch predates ${testsWorkflow}, merge the default branch into it, then comment \`/speckit-implement\``);
  }
}

async function implementationGate(github, repo, pr, entries) {
  const current = await artifacts(github, repo, pr);
  requireSpecification(entries, current.hashes);
  const analysis = latest(entries, ["analyze", "reanalyze"]);
  if (analysis?.result.phase !== "reanalyze") throw new Error("Independent reanalysis is required before implementation");
  requireResult(analysis.result, reviewedDocuments(entries, analysis), current.hashes, { clean: true });
  await approval(github, repo, pr, current.feature, analysis.comment, entries);
}

async function routeRepair(github, repo, payload) {
  const run = payload.workflow_run;
  if (payload.action !== "completed" || !/^speckit\/issue-\d+$/.test(run?.head_branch || "")) return { action: "noop" };
  let number = run.pull_requests?.[0]?.number;
  if (!number) {
    const open = await github.paginate(github.rest.pulls.list,
      { ...repo, state: "open", head: `${repo.owner}:${run.head_branch}`, per_page: 100 });
    number = open.length === 1 ? open[0].number : 0;
  }
  if (!number) return { action: "noop" };
  const { data: pr } = await github.rest.pulls.get({ ...repo, pull_number: number });
  const issue = managedPR(pr, repo);
  const tests = issue ? await testRun(github, repo, pr, run.id) : null;
  if (!["failure", "success"].includes(tests?.conclusion)) return { action: "noop" };
  const comments = await github.paginate(github.rest.issues.listComments, { ...repo, issue_number: number, per_page: 100 });
  const entries = comments.map((comment) => ({ comment, result: parseResult(comment) })).filter((entry) => entry.result);
  const repair = await repairs(github, repo, pr, entries, comments);
  if (!repair) return { action: "noop" };
  // Passing tests on the commit of the last code phase hand the reviewed implementation to human review.
  if (tests.conclusion === "success") {
    return reviewedImplementation(entries, comments) ?
      { action: "ready", issue, pr: number, comment: 0, tests: run.id, head: pr.head.sha } : { action: "noop" };
  }
  const routed = { issue, pr: number, comment: 0, validation: run.id, round: repair.round };
  if (repair.round > maxRepairs) return { action: "exhausted", ...routed };
  try {
    await implementationGate(github, repo, pr, entries);
  } catch (error) {
    error.pr = number;
    throw error;
  }
  return { action: "implement", ...routed };
}

async function routeIssue(github, repo, issue, comment) {
  if (issue.state !== "open") return { action: "noop" };
  const branch = `speckit/issue-${issue.number}`;
  // A PR someone else opened on the branch and closed without merging is not the pipeline's and cannot be deleted.
  const existing = (await github.paginate(github.rest.pulls.list, {
    ...repo, state: "all", head: `${repo.owner}:${branch}`, per_page: 100,
  })).filter((pr) => pr.state !== "closed" || pr.merged_at || pipelineBot(pr.user));
  if (existing.length) {
    const managed = existing.find((pr) => managedPR(pr, repo) === issue.number);
    if (managed) {
      if (latest(await reports(github, repo, managed.number), ["clarify"])) return { action: "noop" };
      return { action: "clarify", issue: issue.number, pr: managed.number, comment: 0 };
    }
    if (existing.some((pr) => pr.merged_at ||
        managedPR(pr, repo, "closed") !== issue.number)) return { action: "noop" };
  }
  try {
    await github.rest.repos.getBranch({ ...repo, branch });
    return { action: "noop" };
  } catch (error) {
    if (error.status !== 404) throw error;
  }
  return { action: "specify", issue: issue.number, pr: 0, comment };
}

async function route({ github, context }) {
  retryReads(github);
  const { payload, repo, eventName } = context;
  // The test run's actor is the App that dispatched it; a repair acts for the maintainer who started the implementation.
  if (eventName === "workflow_run") return routeRepair(github, repo, payload);
  // The previous chunk's run dispatches the next one with the App's token; the chunk acts for the maintainer who started it.
  if (eventName === "workflow_dispatch") {
    if (context.actor !== pipelineApp() && !await maintainer(github, repo, context.actor)) return { action: "noop" };
    return routeChunk(github, repo, payload.inputs);
  }
  const label = payload.label?.name;
  const isIssue = eventName === "issues" && payload.action === "labeled" &&
    label === "speckit:specify" && !payload.issue?.pull_request;
  const isLabel = eventName === "pull_request_target" && payload.action === "labeled" &&
    ["speckit:plan-execution", "speckit:implement"].includes(label);
  const isReview = eventName === "pull_request_review" && payload.action === "submitted";
  const source = isReview ? payload.review :
    eventName === "issue_comment" && payload.action === "created" ? payload.comment : null;
  const command = source?.user?.type === "User" && source.user.login === context.actor && parseCommand(source.body);
  // A maintainer ticking boxes in the remediation proposal edits the bot's comment; the sender is the maintainer.
  const isEdit = eventName === "issue_comment" && payload.action === "edited" && pipelineBot(payload.comment?.user) &&
    payload.sender?.type === "User" && payload.sender.login === context.actor &&
    proposalMarker.test(payload.comment.body || "");
  if ((!isIssue && !isLabel && !command && !isEdit) ||
      !await maintainer(github, repo, context.actor)) return { action: "noop" };
  if (isIssue) return routeIssue(github, repo, payload.issue, 0);
  if (isEdit) return routeProposal(github, repo, payload);
  if (command) {
    if (!commands.includes(command.phase)) {
      const meant = closestCommand(command.phase);
      throw new Error(`Unsupported Spec Kit command: ${commandName(command.phase)}` +
        (meant ? `. Did you mean \`${commandName(meant)}\`?` : ""));
    }
    if (isReview && !reviewCommands.includes(command.phase)) {
      throw new Error(`${commandName(command.phase)} runs in a pull request comment, not a review`);
    }
    const onPR = isReview || Boolean(payload.issue.pull_request);
    if (command.phase === "specify") {
      if (onPR) throw new Error("/speckit-specify runs on an issue, not a pull request");
      if (command.argument) throw new Error("/speckit-specify takes no argument; edit the issue instead");
      return routeIssue(github, repo, payload.issue, payload.comment.id);
    }
    if (!onPR) throw new Error(`${commandName(command.phase)} runs on a Spec Kit pull request`);
  }
  const number = command && !isReview ? payload.issue.number : payload.pull_request.number;
  const { data: pr } = await github.rest.pulls.get({ ...repo, pull_number: number });
  const issue = managedPR(pr, repo);
  if (!issue) return { action: "noop" };
  const entries = await reports(github, repo, number);
  const comment = command && !isReview ? payload.comment.id : 0;
  const routed = (action) => ({ action, issue, pr: number, comment, ...(isReview ? { review: payload.review.id } : {}) });
  // Before implementation there is only the plan to review, so the review takes the planning focus.
  if (command?.phase === "architecture-review") return routed(current(entries).implement ? "review" : "planreview");
  if (command?.phase === "clarify") {
    const pending = latest(entries, ["clarify"]);
    if (!isReview && pending?.result.status === "waiting") {
      if (!command.argument) throw new Error("Answer the pending questions with /speckit-clarify followed by your answers");
      if (comment <= (pending.result.answer_id || pending.comment.id)) return { action: "noop" };
    }
    return routed("clarify");
  }
  const action = command?.phase ?? (label === "speckit:implement" ? "implement" : "plan");
  if (action === "implement") {
    await implementationGate(github, repo, pr, entries);
  } else {
    requireSpecification(entries, (await artifacts(github, repo, pr)).hashes);
    await clarification(github, repo, pr, entries);
  }
  return routed(action);
}

async function prepare({ github, context, inputs }) {
  retryReads(github);
  const repairing = Number(inputs.validation) > 0;
  const continuing = Number(inputs.continuation) > 0;
  if (repairing && inputs.phase !== "implement") throw new Error("Only implementation repairs container test failures");
  if (continuing && (inputs.phase !== "implement" || repairing)) throw new Error("Only an implementation continues in chunks");
  // A repair or a later chunk is re-authorized below from the maintainer's implementation run, not from its actor.
  if (!repairing && !continuing && !await maintainer(github, context.repo, context.actor)) {
    throw new Error("Maintainer permission is required");
  }
  const run = `${context.runId}/${process.env.GITHUB_RUN_ATTEMPT}`;
  const data = { phase: inputs.phase, run, repository: `${context.repo.owner}/${context.repo.repo}` };
  if (inputs.phase === "specify") {
    const command = Number(inputs.comment)
      ? await maintainerCommand(github, context.repo, Number(inputs.comment), Number(inputs.issue), "specify") : null;
    if (command?.argument) throw new Error("/speckit-specify takes no argument; edit the issue instead");
    const { data: issue } = await github.rest.issues.get({ ...context.repo, issue_number: Number(inputs.issue) });
    if (issue.pull_request || issue.state !== "open" ||
        (!command && !issue.labels.some((label) => label.name === "speckit:specify"))) {
      throw new Error("Issue is not eligible for specification");
    }
    Object.assign(data, { issue: issue.number, title: issue.title, body: issue.body || "", branch: `speckit/issue-${issue.number}` });
  } else {
    if (!phases.includes(inputs.phase)) throw new Error("Unsupported Spec Kit phase");
    const { data: pr } = await github.rest.pulls.get({ ...context.repo, pull_number: Number(inputs.pr) });
    if (!managedPR(pr, context.repo)) throw new Error("Only managed, same-repository draft PRs are eligible");
    if (!pr.title?.startsWith(titlePrefix)) {
      throw new Error(`Rename the pull request title to start with \`${titlePrefix.trim()}\`, then repeat the command`);
    }
    const current = await artifacts(github, context.repo, pr);
    const entries = await reports(github, context.repo, pr.number);
    const previous = {
      tasks: ["plan"], analyze: ["tasks"],
      remediate: ["analyze"], reanalyze: ["remediate"], implement: ["analyze", "reanalyze"],
      "remediate-review": codePhases, "apply-review": codePhases,
    }[inputs.phase];
    if (inputs.phase === "plan") {
      data.previous = requireSpecification(entries, current.hashes);
      const accepted = await clarification(github, context.repo, pr, entries);
      if (accepted) data.clarification = accepted;
    } else if (previous) {
      const upstream = latest(entries, previous);
      data.previous = upstream?.result;
      if (inputs.phase === "implement" && data.previous?.phase !== "reanalyze") {
        throw new Error("Independent reanalysis is required before implementation");
      }
      if (reviewPhases.includes(inputs.phase) && !data.previous) {
        throw new Error("A completed implementation is required before remediation");
      }
      const required = inputs.phase === "tasks" ? ["spec.md", "plan.md"] :
        codePhases.includes(inputs.phase) ? reviewedDocuments(entries, upstream) : documents;
      requireResult(data.previous, required, current.hashes, {
        clean: inputs.phase === "implement",
        run: ["tasks", "analyze", "remediate", "reanalyze"].includes(inputs.phase) ? run : undefined,
      });
      if (inputs.phase === "implement") {
        data.approval = await approval(github, context.repo, pr, current.feature, upstream.comment, entries);
      }
      if (reviewPhases.includes(inputs.phase)) {
        data.review = await reviewContext(github, context, pr, inputs);
      }
      if (inputs.phase === "remediate") {
        const review = await planReviewContext(github, context, pr);
        if (review) data.review = review;
      }
      let chunk = 1;
      if (continuing) {
        const comments = await github.paginate(github.rest.issues.listComments,
          { ...context.repo, issue_number: pr.number, per_page: 100 });
        const next = await continuation(github, context.repo, pr, entries, comments);
        if (!next || next.after !== Number(inputs.continuation)) throw new Error("This implementation chunk is not eligible to continue");
        chunk = next.chunk;
      }
      const tasks = inputs.phase === "implement" && !repairing && nextChunk(current.files[`${current.feature}/tasks.md`]);
      if (tasks) {
        data.chunk = { index: chunk, max: maxChunks, started: new Date().toISOString(), minutes: chunkMinutes, ...tasks };
      }
      if (repairing) {
        const comments = await github.paginate(github.rest.issues.listComments,
          { ...context.repo, issue_number: pr.number, per_page: 100 });
        const repair = await repairs(github, context.repo, pr, entries, comments);
        const failure = await testFailure(github, context.repo, pr, Number(inputs.validation));
        if (!repair || repair.round > maxRepairs || !failure) throw new Error("This container test failure is not eligible for a repair");
        data.validation = { round: repair.round, max: maxRepairs, ...failure, reports: `${directory}/validation` };
      }
    }
    Object.assign(data, { pr: pr.number, head: pr.head.sha, branch: pr.head.ref, feature: current.feature });
    if (Number(inputs.comment) && Number(inputs.review)) throw new Error("A phase accepts one maintainer command");
    if (Number(inputs.review)) {
      if (!reviewCommands.includes(inputs.phase)) throw new Error("Only clarify and plan accept a review command");
      data.command = await reviewCommand(github, context.repo, Number(inputs.review), pr.number, inputs.phase);
      const pending = inputs.phase === "clarify" ? latest(entries, ["clarify"]) : undefined;
      if (pending?.result.status === "waiting") data.pending_questions = pending.result.questions;
    } else if (Number(inputs.comment)) {
      if (!commands.includes(inputs.phase)) throw new Error("Only command entry phases accept a maintainer command");
      const command = await maintainerCommand(github, context.repo, Number(inputs.comment), pr.number, inputs.phase);
      const pending = inputs.phase === "clarify" ? latest(entries, ["clarify"]) : undefined;
      if (pending?.result.status === "waiting") {
        if (!command.argument || command.id <= (pending.result.answer_id || pending.comment.id)) {
          throw new Error("Comment is not an eligible maintainer clarification answer");
        }
        Object.assign(data, { answer: { id: command.id, body: command.argument, author: command.author }, previous: pending.result });
      } else {
        data.command = command;
      }
    }
  }
  fs.mkdirSync(directory, { recursive: true });
  fs.writeFileSync(`${directory}/context.json`, JSON.stringify(data, null, 2));
  return data;
}

async function publishedResult(github, context, comment, phase) {
  if (!Number.isSafeInteger(Number(comment)) || Number(comment) <= 0) throw new Error("Worker did not publish a result comment");
  const { data: posted } = await github.rest.issues.getComment({ ...context.repo, comment_id: Number(comment) });
  const result = parseResult(posted);
  if (!result || result.phase !== phase || result.run.split("/")[0] !== String(context.runId)) {
    throw new Error("Worker result provenance does not match this phase and run");
  }
  const number = Number(posted.issue_url.split("/").pop());
  const { data: pr } = await github.rest.pulls.get({ ...context.repo, pull_number: number });
  if (!managedPR(pr, context.repo)) throw new Error("Worker result is not on a managed draft PR");
  return { posted, result, pr, current: await artifacts(github, context.repo, pr) };
}

async function verify({ github, context, comment, phase }) {
  retryReads(github);
  const { result, current } = await publishedResult(github, context, comment, phase);
  if (phase === "clarify" && result.status === "waiting") {
    for (const name of ["spec.md"]) {
      if (result.files[`${result.feature}/${name}`] !== current.hashes[`${result.feature}/${name}`]) {
        throw new Error("Specification changed while questions were generated");
      }
    }
    return result;
  }
  // Blocking reanalysis findings are not a verification failure: the approvals job withdraws the approval
  // comment, the report lists the findings, and routing to implementation still requires a clean reanalysis.
  // A chunk leaves later tasks open for the next one, which writeResult held to this chunk's tasks.
  if (phase === "implement" && result.status === "partial") {
    requireUnchanged(result, documents, current.hashes);
    return result;
  }
  requireResult(result, phase === "clarify" ? ["spec.md"] : documents, current.hashes);
  if (codePhases.includes(phase) && [...taskStates(current.files[`${current.feature}/tasks.md`]).values()].includes(false)) {
    throw new Error("Implementation left unfinished tasks");
  }
  return result;
}

function quoted(text) {
  return text.replace(/@/g, "@\u200b").replace(/</g, "&lt;");
}

// Agent output reaches the PR through gh-aw safe outputs, which always append this footer. Only the
// trusted jobs below post without it, so an agent can never author an approval or status comment.
async function botComments(github, repo, number, matches) {
  const comments = await github.paginate(github.rest.issues.listComments, { ...repo, issue_number: number, per_page: 100 });
  return comments.filter((entry) => pipelineBot(entry.user) && matches(entry.body || "") &&
    !(entry.body || "").includes("<!-- gh-aw-agentic-workflow:"));
}

async function publishApprovals({ github, context, comment }) {
  retryReads(github);
  const { repo } = context;
  const { posted, result, pr, current } = await publishedResult(github, context, comment, "reanalyze");
  requireResult(result, documents, current.hashes);
  for (const stale of await botComments(github, repo, pr.number, (body) => approvalMarker.test(body))) {
    await github.rest.issues.deleteComment({ ...repo, comment_id: stale.id });
  }
  if (result.findings.some((finding) => blocking.includes(finding.severity))) return null;
  const items = (result.approvals || []).map((item) => ({ ...item, ...approvalLocation(item.location) }));
  const lengths = {};
  for (const item of items) {
    if (![`${current.feature}/`, "adrs/", "api/"].some((prefix) => item.path.startsWith(prefix))) {
      throw new Error(`Approval item must point into ${current.feature}/, adrs/, or api/: ${item.path}`);
    }
    lengths[item.path] ??= (await readBlob(github, repo, pr.head.sha, item.path)).text.split("\n").length;
    if (item.end > lengths[item.path]) throw new Error(`Approval item location is past the end of ${item.path}`);
  }
  const state = {
    reanalysis: posted.id, head: pr.head.sha, items: items.length,
    ...await fingerprint(github, repo, pr.head.sha, current.feature,
      items.map((item) => item.path).filter((name) => !name.startsWith(`${current.feature}/`))),
  };
  const commit = `\`${pr.head.sha.slice(0, 7)}\``;
  const lines = items.length ? [
    `React with 👍 to approve all ${items.length} item${items.length === 1 ? "" : "s"} below for commit ${commit}. ` +
      "Then comment `/speckit-implement`.",
    "",
    "| Item | Type | Decision | Details |",
    "| --- | --- | --- | --- |",
    ...items.map((item, index) => {
      const range = item.end === item.start ? `${item.start}` : `${item.start}-${item.end}`;
      const anchor = item.end === item.start ? `L${item.start}` : `L${item.start}-L${item.end}`;
      const url = `https://github.com/${repo.owner}/${repo.repo}/blob/${pr.head.sha}/${item.path}#${anchor}`;
      const title = quoted(item.title).replace(/[\\|]/g, "\\$&");
      return `| A${index + 1} | ${approvalKinds[item.kind]} | ${title} | [\`${item.path}:${range}\`](${url}) |`;
    }),
    "",
    "To change a decision instead, comment `/speckit-plan` with the change. " +
      "The pipeline updates every affected artifact and replaces this comment.",
  ] : [
    `No API change, ADR, or consequential decision needs approval for commit ${commit}. ` +
      "Comment `/speckit-implement` to start implementation.",
  ];
  const body = ["## Spec Kit approval", "", ...lines, "", `<!-- speckit-approval: ${JSON.stringify(state)} -->`, ""];
  const { data } = await github.rest.issues.createComment({ ...repo, issue_number: pr.number, body: body.join("\n") });
  return data;
}

async function approval(github, repo, pr, feature, reanalysis, entries) {
  const [published] = (await botComments(github, repo, pr.number, (body) => approvalMarker.test(body)))
    .sort((a, b) => b.id - a.id);
  if (!published) throw new Error("No approval comment exists yet. Comment `/speckit-plan` to publish one");
  let state;
  try {
    state = JSON.parse(published.body.match(approvalMarker)[1]);
  } catch {
    throw new Error(`The approval comment ${published.html_url} is malformed. Comment \`/speckit-plan\` to replace it`);
  }
  if (state.reanalysis !== reanalysis.id) {
    throw new Error(`The approval comment ${published.html_url} belongs to an earlier reanalysis. ` +
      "Comment `/speckit-plan` to replace it");
  }
  // Implementation ticks tasks and moves ADR drafts, so the reviewed state is only enforced until it starts.
  const started = entries.some((entry) => entry.result.phase === "implement" && entry.comment.id > published.id);
  const files = state.files && typeof state.files === "object" ? state.files : {};
  const current = started ? state : await fingerprint(github, repo, pr.head.sha, feature, Object.keys(files));
  if (current.tree !== state.tree || JSON.stringify(current.files) !== JSON.stringify(files)) {
    throw new Error(`Feature artifacts changed after the approval comment ${published.html_url}. ` +
      "Comment `/speckit-plan` to refresh it");
  }
  const record = { url: published.html_url, items: state.items, approvers: [] };
  if (!state.items) return record;
  record.approvers = await signoffs(github, repo, published, "Comment `/speckit-plan` with the requested change");
  if (!record.approvers.length) {
    throw new Error(`Approval pending: a maintainer must react with 👍 to ${published.html_url}`);
  }
  return record;
}

// A maintainer's 👍 after the comment's last edit signs it off; any maintainer's 👎 vetoes it.
async function signoffs(github, repo, published, change) {
  const since = Date.parse(published.updated_at);
  const reactions = await github.paginate(github.rest.reactions.listForIssueComment,
    { ...repo, comment_id: published.id, per_page: 100 });
  const approvers = [];
  for (const reaction of reactions) {
    if (!["+1", "-1"].includes(reaction.content) || reaction.user?.type !== "User" ||
        !(Date.parse(reaction.created_at) >= since) || !await maintainer(github, repo, reaction.user.login)) continue;
    if (reaction.content === "-1") {
      throw new Error(`Maintainer \`${reaction.user.login}\` reacted 👎 to ${published.html_url}. ${change}`);
    }
    approvers.push({ login: reaction.user.login, at: reaction.created_at });
  }
  return approvers;
}

// The clarify worker answers its own questions so the specification stays complete. The clarification comment
// lists those answers, and a maintainer's 👍 on it accepts them before planning builds on them.
async function publishClarifications({ github, context, comment }) {
  retryReads(github);
  const { repo } = context;
  const { posted, result, pr, current } = await publishedResult(github, context, comment, "clarify");
  const items = result.status === "complete" ? result.clarifications || [] : [];
  const lengths = {};
  const link = async (text, location) => {
    const { path: name, start, end } = approvalLocation(location);
    if (!name.startsWith(`${current.feature}/`)) {
      throw new Error(`Clarification locations must point into ${current.feature}/: ${name}`);
    }
    lengths[name] ??= (await readBlob(github, repo, pr.head.sha, name)).text.split("\n").length;
    if (end > lengths[name]) throw new Error(`Clarification location is past the end of ${name}`);
    const anchor = end === start ? `L${start}` : `L${start}-L${end}`;
    const label = linkLabel(text);
    return `[${label}](https://github.com/${repo.owner}/${repo.repo}/blob/${pr.head.sha}/${name}#${anchor})`;
  };
  const rows = [];
  for (const [index, item] of items.entries()) {
    const alternatives = [];
    for (const entry of item.alternatives) alternatives.push(await link(entry.option, entry.location));
    rows.push(`| Q${index + 1} ${cell(item.question)} | ${await link(item.answer, item.location)} | ${alternatives.join(" · ")} |`);
  }
  const stale = await botComments(github, repo, pr.number, (body) => clarificationMarker.test(body));
  const removeStale = async () => {
    for (const entry of stale) await github.rest.issues.deleteComment({ ...repo, comment_id: entry.id });
  };
  // Without a replacement, the old comment stays while the specification still holds answers awaiting a 👍.
  if (!items.length) {
    if (!(await proposedAnswers(github, repo, pr.head.sha, current.feature)).length) await removeStale();
    return null;
  }
  const state = { clarify: posted.id, head: pr.head.sha, items: items.length };
  const answers = items.length === 1 ? "the 1 recommended answer" : `the ${items.length} recommended answers`;
  const body = [
    "## Spec Kit clarification", "",
    `React with 👍 to accept ${answers} below for commit \`${pr.head.sha.slice(0, 7)}\`. Then comment \`/speckit-plan\`.`, "",
    "| Question | Recommended answer | Alternatives |",
    "| --- | --- | --- |",
    ...rows, "",
    "To choose another answer, comment `/speckit-clarify` with your answer. " +
      "The pipeline updates the specification and replaces this comment.",
    "", `<!-- speckit-clarification: ${JSON.stringify(state)} -->`, "",
  ];
  const { data } = await github.rest.issues.createComment({ ...repo, issue_number: pr.number, body: body.join("\n") });
  await removeStale();
  return data;
}

// Lines of the specification's Clarifications section that still mark an answer "(Proposed)", awaiting a 👍.
async function proposedAnswers(github, repo, ref, feature) {
  const lines = (await readBlob(github, repo, ref, `${feature}/spec.md`)).text.split("\n");
  const start = lines.findIndex((line) => /^##\s+Clarifications\b/.test(line));
  const proposed = [];
  for (let index = start + 1; start >= 0 && index < lines.length && !/^##\s/.test(lines[index]); index++) {
    if (lines[index].includes("(Proposed)")) proposed.push(index + 1);
  }
  return proposed;
}

async function clarification(github, repo, pr, entries) {
  const clarify = latest(entries, ["clarify"]);
  if (!clarify) return null;
  const answers = clarify.result.clarifications || [];
  // A later clarification may list fewer answers while the specification still proposes earlier ones.
  const proposed = await proposedAnswers(github, repo, pr.head.sha, clarify.result.feature);
  if (proposed.length > answers.length) {
    const spec = `${clarify.result.feature}/spec.md`;
    throw new Error(`${spec} still marks ${proposed.length} answer(s) Proposed at line(s) ${proposed.join(", ")}, ` +
      `but the latest clarification lists ${answers.length}. Comment \`/speckit-clarify\` to publish them again`);
  }
  if (!answers.length) return null;
  const [published] = (await botComments(github, repo, pr.number, (body) => clarificationMarker.test(body)))
    .sort((a, b) => b.id - a.id);
  if (!published) throw new Error("No clarification comment exists yet. Comment `/speckit-clarify` to publish one");
  let state;
  try {
    state = JSON.parse(published.body.match(clarificationMarker)[1]);
  } catch {
    throw new Error(`The clarification comment ${published.html_url} is malformed. Comment \`/speckit-clarify\` to replace it`);
  }
  if (state.clarify !== clarify.comment.id) {
    throw new Error(`The clarification comment ${published.html_url} belongs to an earlier clarification. ` +
      "Comment `/speckit-clarify` to replace it");
  }
  const approvers = await signoffs(github, repo, published, "Comment `/speckit-clarify` with your answer");
  if (!approvers.length) {
    throw new Error(`Clarification pending: a maintainer must react with 👍 to ${published.html_url}`);
  }
  return { url: published.html_url, items: answers.length, answers, approvers };
}

function runURL(repo, id) {
  return `https://github.com/${repo.owner}/${repo.repo}/actions/runs/${id}`;
}

function reviewText(value, limit) {
  return typeof value === "string" && value.trim() && value.length <= limit && !/[\r\n]/.test(value);
}

// The architecture review's machine-readable state, produced by its worker and consumed by the remediation phases.
function validateReviewState(state) {
  if (!/^\d+\/\d+$/.test(state.run) || !/^[0-9a-f]{40}$/.test(state.head) ||
      !Number.isSafeInteger(state.pr) || state.pr <= 0 || !Object.hasOwn(reviewRecommendations, state.recommendation) ||
      typeof state.summary !== "string" || !state.findings || typeof state.findings !== "object" ||
      Object.keys(reviewSeverities).some((severity) => !Number.isSafeInteger(state.findings[severity])) ||
      !Array.isArray(state.failed) || state.failed.some((name) => !reviewDimensions.includes(name))) {
    throw new Error("Invalid architecture review state");
  }
  if (!Array.isArray(state.items) || state.items.length > maxReviewItems) {
    throw new Error(`Review items must list at most ${maxReviewItems} findings`);
  }
  const ids = new Set();
  for (const item of state.items) {
    if (!item || typeof item !== "object" || !/^F\d+$/.test(item.id) || ids.has(item.id)) throw new Error("Invalid review item id");
    ids.add(item.id);
    if (!Object.hasOwn(reviewSeverities, item.severity) || !reviewDimensions.includes(item.dimension) ||
        !reviewBuckets.includes(item.bucket) || !reviewText(item.title, 200)) {
      throw new Error(`Invalid review item ${item.id}`);
    }
    if (item.severity !== "GREEN" && item.bucket === "note") {
      throw new Error(`Review item ${item.id} needs a remediation bucket: auto, proposed, or question`);
    }
    if (["auto", "proposed"].includes(item.bucket) && !reviewText(item.change, 600)) {
      throw new Error(`Review item ${item.id} needs a one-line recommended change`);
    }
    if (item.alternative !== undefined && !reviewText(item.alternative, 600)) {
      throw new Error(`Review item ${item.id} has an invalid alternative`);
    }
    if (item.bucket === "question" && !reviewText(item.question, 600)) {
      throw new Error(`Review item ${item.id} needs a one-line question`);
    }
  }
  for (const severity of Object.keys(reviewSeverities)) {
    if (state.findings[severity] !== state.items.filter((item) => item.severity === severity).length) {
      throw new Error("Review finding counts do not match the listed items");
    }
  }
  return state;
}

// Only the review worker's safe output carries the workflow footer, so an agent comment cannot pose as a review.
function parseReview(comment) {
  const body = comment.body || "";
  const issue = comment.issue_url?.match(/^https:\/\/api\.github\.com\/repos\/([^/]+)\/([^/]+)\/issues\/(\d+)$/);
  if (!pipelineBot(comment.user) || !issue || body.split("<!-- gh-aw-workflow-call-id:").length !== 2) return null;
  const footer = body.match(/^<!-- gh-aw-workflow-call-id: ([^/\s]+)\/([^/\s]+)\/architecture-review -->$/m);
  if (!footer || footer[1] !== issue[1] || footer[2] !== issue[2]) return null;
  const sections = body.split(reviewMarker);
  if (sections.length !== 2) return null;
  const blocks = [...sections[1].matchAll(/^```json\n([\s\S]*?)\n```$/gm)];
  if (blocks.length !== 1) return null;
  try {
    const state = validateReviewState(JSON.parse(blocks[0][1]));
    return state.pr === Number(issue[3]) ? state : null;
  } catch {
    return null;
  }
}

function latestReview(comments, head) {
  return comments.map((comment) => ({ comment, review: parseReview(comment) }))
    .filter((entry) => entry.review && entry.review.head === head).sort((a, b) => b.comment.id - a.comment.id)[0];
}

function parseProposal(comment) {
  const body = comment.body || "";
  if (!pipelineBot(comment.user) || body.includes("<!-- gh-aw-agentic-workflow:") ||
      body.match(new RegExp(proposalMarker.source, "gm"))?.length !== 1) return null;
  let state;
  try {
    state = JSON.parse(body.match(proposalMarker)[1]);
  } catch {
    return null;
  }
  if (!Number.isSafeInteger(state.review) || state.review <= 0 || !/^[0-9a-f]{40}$/.test(state.head) ||
      !state.items || typeof state.items !== "object" || Array.isArray(state.items) ||
      Object.entries(state.items).some(([id, finding]) => !/^P\d+$/.test(id) || !/^F\d+$/.test(finding))) return null;
  const selected = [];
  for (const [, mark, id] of body.matchAll(/^- \[([ xX])\] \*\*(P\d+)\*\*/gm)) {
    if (!Object.hasOwn(state.items, id) || selected.includes(id)) return null;
    if (mark !== " ") selected.push(id);
  }
  const apply = /^- \[[xX]\] \*\*Apply the selected items\*\*/m.test(body);
  return { review: state.review, head: state.head, items: state.items, selected, apply };
}

// Ticking a checkbox is the only edit a maintainer makes to the proposal; anything else is ignored.
function checkboxEdit(from, to) {
  const normalize = (text) => typeof text === "string" && text.replace(/^- \[[xX]\]/gm, "- [ ]");
  return Boolean(normalize(from)) && normalize(from) === normalize(to);
}

async function routeProposal(github, repo, payload) {
  let comment;
  try {
    ({ data: comment } = await github.rest.issues.getComment({ ...repo, comment_id: payload.comment.id }));
  } catch (error) {
    if (error.status === 404) return { action: "noop" };
    throw error;
  }
  const proposal = parseProposal(comment);
  if (!proposal || !checkboxEdit(payload.changes?.body?.from, comment.body) || !proposal.apply) return { action: "noop" };
  if (!proposal.selected.length) throw new Error("Tick at least one item before ticking Apply");
  const number = payload.issue.number;
  const { data: pr } = await github.rest.pulls.get({ ...repo, pull_number: number });
  const issue = managedPR(pr, repo);
  if (!issue) return { action: "noop" };
  if (pr.head.sha !== proposal.head) {
    throw new Error("The pull request changed after the proposal. Comment `/architecture-review` to review the current commit");
  }
  return { action: "apply", issue, pr: number, comment: 0, proposal: comment.id };
}

async function reviewContext(github, context, pr, inputs) {
  const { repo } = context;
  const comments = await github.paginate(github.rest.issues.listComments, { ...repo, issue_number: pr.number, per_page: 100 });
  if (inputs.phase === "apply-review") {
    const { data: comment } = await github.rest.issues.getComment({ ...repo, comment_id: Number(inputs.proposal) });
    const proposal = parseProposal(comment);
    if (!proposal || !proposal.apply || !proposal.selected.length || !comment.issue_url?.endsWith(`/issues/${pr.number}`)) {
      throw new Error("Comment is not an applicable remediation proposal");
    }
    if (proposal.head !== pr.head.sha) throw new Error("The pull request changed after the proposal");
    const source = comments.find((entry) => entry.id === proposal.review);
    const review = source && parseReview(source);
    if (!review || review.head !== pr.head.sha) throw new Error("The proposal's architecture review is missing or stale");
    const items = proposal.selected.map((id) => review.items.find((item) => item.id === proposal.items[id])).filter(Boolean);
    if (items.length !== proposal.selected.length) throw new Error("The proposal selects findings the review does not list");
    return {
      url: source.html_url, items,
      proposal: { id: comment.id, url: comment.html_url, selected: proposal.selected, approver: context.actor, at: comment.updated_at },
    };
  }
  const entry = latestReview(comments, pr.head.sha);
  if (!entry) throw new Error("No architecture review exists for the current commit");
  const items = entry.review.items.filter((item) => item.bucket === "auto");
  if (!items.length) throw new Error("The architecture review has nothing to remediate automatically");
  return { url: entry.comment.html_url, items };
}

// Planning reviews the plan beside the analysis, so remediation applies both. A review from another run or
// commit, or a failed review, leaves remediation to the analysis findings.
async function planReviewContext(github, context, pr) {
  const comments = await github.paginate(github.rest.issues.listComments, { ...context.repo, issue_number: pr.number, per_page: 100 });
  const entry = latestReview(comments, pr.head.sha);
  if (!entry || entry.review.run.split("/")[0] !== String(context.runId)) return undefined;
  return { id: entry.comment.id, url: entry.comment.html_url, recommendation: entry.review.recommendation, items: entry.review.items };
}

// Remediation changes code, so it needs a completed implementation, remediation, or apply phase on the PR.
async function remediable({ github, context, pr }) {
  retryReads(github);
  const entries = await reports(github, context.repo, Number(pr));
  return latest(entries, codePhases)?.result.status === "complete";
}

// The proposal lists what the latest review leaves to the maintainer; a later review replaces it.
// Before implementation there is nothing to apply yet, so the review's findings wait for the next review.
// In a planning run, remediation applies the plan review and may push on top of the reviewed commit (or leave
// the head unchanged when no edits are needed); its findings are applied, and it proposes nothing.
async function publishProposals({ github, context, review, remediable = true, remediation = null }) {
  retryReads(github);
  const { repo } = context;
  if (!Number.isSafeInteger(Number(review)) || Number(review) <= 0) throw new Error("Worker did not publish a review comment");
  const { data: posted } = await github.rest.issues.getComment({ ...repo, comment_id: Number(review) });
  const state = parseReview(posted);
  if (!state || state.run.split("/")[0] !== String(context.runId)) throw new Error("Review provenance does not match this run");
  const { data: pr } = await github.rest.pulls.get({ ...repo, pull_number: state.pr });
  if (!managedPR(pr, repo)) throw new Error("Review is not on a managed draft PR");
  let expectedHead = state.head;
  if (remediation) {
    const id = Number(remediation.comment);
    if (!Number.isSafeInteger(id) || id <= 0) throw new Error("Remediation did not publish a result comment");
    const { data: comment } = await github.rest.issues.getComment({ ...repo, comment_id: id });
    const applied = parseResult(comment);
    if (!applied || applied.phase !== "remediate" || runOf(applied) !== String(context.runId) ||
        Number(comment.issue_url.split("/").pop()) !== state.pr) {
      throw new Error("Remediation provenance does not match this run");
    }
    if (applied.review !== posted.id) throw new Error("The pull request changed while it was reviewed");
    if (remediation.commit) {
      if (typeof remediation.commit !== "string" || !/^[0-9a-f]{40}$/.test(remediation.commit)) {
        throw new Error("Invalid remediation commit");
      }
      expectedHead = remediation.commit;
    }
  }
  if (pr.head.sha !== expectedHead) throw new Error("The pull request changed while it was reviewed");
  for (const stale of await botComments(github, repo, pr.number, (body) => proposalMarker.test(body))) {
    await github.rest.issues.deleteComment({ ...repo, comment_id: stale.id });
  }
  const actionable = state.items.filter((item) => ["auto", "proposed"].includes(item.bucket));
  const questions = state.items.filter((item) => item.bucket === "question");
  const result = {
    comment_id: "", recommendation: state.recommendation, questions: questions.length,
    remediable: Boolean(remediable) && !remediation,
  };
  if (!result.remediable || (!actionable.length && !questions.length)) return result;
  const items = {};
  const lines = actionable.map((item, index) => {
    const id = `P${index + 1}`;
    items[id] = item.id;
    return `- [${item.bucket === "auto" ? "x" : " "}] **${id}** ${reviewSeverities[item.severity]} ${quoted(item.title)}.` +
      `${item.bucket === "auto" ? " Automatic fix, untick to skip." : ""} Recommended: ${quoted(item.change)}` +
      `${item.alternative ? ` Alternative: ${quoted(item.alternative)}` : ""}`;
  });
  const commit = `\`${pr.head.sha.slice(0, 7)}\``;
  const body = ["## Spec Kit remediation proposal", "",
    ...(actionable.length ? [
      `The [architecture review](${posted.html_url}) of commit ${commit} needs your decision on the items below. ` +
        `Tick the items to apply, then tick ${applyBox}. The pipeline applies them, pushes, and reviews the result. ` +
        "Unticked items stay open.", "", ...lines, `- [ ] ${applyBox}`,
    ] : [`The [architecture review](${posted.html_url}) of commit ${commit} left only open questions.`]),
    ...(questions.length ? ["", "Open questions, answered with `/speckit-plan <decision>`:",
      ...questions.map((item) => `- ${reviewSeverities[item.severity]} **${quoted(item.title)}**: ${quoted(item.question)}`)] : []),
    "", `<!-- speckit-proposal: ${JSON.stringify({ review: posted.id, head: pr.head.sha, items })} -->`, ""];
  const { data } = await github.rest.issues.createComment({ ...repo, issue_number: pr.number, body: body.join("\n") });
  return { ...result, comment_id: String(data.id) };
}

function runOf(result) {
  return result.run.split("/")[0];
}

function phaseLabel(result) {
  return result.repair ? `Repair ${result.repair}` : result.chunk ? `${labels[result.phase]} chunk ${result.chunk}` : labels[result.phase];
}

// A repair or a later chunk has no maintainer actor; the route job authorized it and names the PR only when it did.
async function authorized(github, context, route) {
  if (context.eventName === "workflow_run" || context.eventName === "workflow_dispatch") return Number(route?.outputs?.pr) > 0;
  return maintainer(github, context.repo, context.actor);
}

function cell(text) {
  return quoted(text).replace(/[\\|]/g, "\\$&");
}

// A link label inside a table cell escapes the cell's characters and the link's brackets.
function linkLabel(text) {
  return quoted(text).replace(/[\\|[\]]/g, "\\$&");
}

function outcome(result) {
  if (result.status === "blocked") return "⛔";
  if (result.status === "waiting") return "⏸";
  if (result.status === "partial") return "⏩";
  if (["analyze", "reanalyze"].includes(result.phase) &&
      result.findings.some((finding) => blocking.includes(finding.severity))) return "⚠️";
  return "✅";
}

function severities(findings) {
  const counts = ["CRITICAL", "HIGH", "MEDIUM", "LOW"]
    .map((severity) => [severity, findings.filter((finding) => finding.severity === severity).length])
    .filter(([, count]) => count);
  return counts.length ? counts.map(([severity, count]) => `${count} ${severity}`).join(" · ") : "no findings";
}

// A rerun of an earlier phase supersedes every later result, so only results newer than their predecessor count.
function current(entries) {
  const stages = {};
  let floor = 0;
  for (const phase of phases) {
    const entry = latest(entries, [phase]);
    if (entry && entry.comment.id > floor) {
      stages[phase] = entry;
      floor = entry.comment.id;
    }
  }
  return stages;
}

function progress(stages, { active, approve, review }) {
  const reached = active ? phases.indexOf(active) : -1;
  const steps = [["Specify", "✅"]];
  for (const phase of phases) {
    if (phase === "implement") steps.push(["Approve", approve || "○"]);
    if (phase === "remediate-review") steps.push(["Review", review || "○"]);
    const icon = phase === active ? "⏳" : reached >= 0 && phases.indexOf(phase) > reached ? "○" :
      stages[phase] ? outcome(stages[phase].result) : "○";
    steps.push([labels[phase], icon]);
  }
  const focus = active ? labels[active] : approve && approve !== "○" && !stages.implement ? "Approve" :
    labels[phases.filter((phase) => stages[phase]).at(-1)];
  return steps.map(([name, icon]) => name === focus ? `**${name} ${icon}**` : `${name} ${icon}`).join(" › ");
}

// gh-aw appends this footer to every agent comment, including its "Commit pushed" notices.
function agentComments(comments, repo, run) {
  const escape = (text) => text.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  const footer = new RegExp(`^> Generated by \\[[^\\]\\n]+\\]\\(${escape(runURL(repo, run))}\\)`, "m");
  return comments.filter((entry) => pipelineBot(entry.user) && footer.test(entry.body || "") &&
    !(entry.body || "").includes(statusMarker) && !approvalMarker.test(entry.body || "") &&
    !(entry.body || "").includes(reviewMarker));
}

// The architecture review and its remediation run in the same pipeline; their comments are the workers' own.
// Planning includes its own review, whose findings remediation applies to the plan rather than the code.
function reviewLines(needs, repo, number) {
  const [name, final] = ["rereview", "review", "planreview"].map((job) => [job, needs[job]])
    .find(([, job]) => job && job.result !== "skipped") || [];
  if (!final) return [];
  const subject = name === "planreview" ? "Architecture review of the plan" : "Architecture review";
  const url = (id) => `https://github.com/${repo.owner}/${repo.repo}/pull/${number}#issuecomment-${id}`;
  const id = Number(final.outputs?.comment_id);
  if (final.result !== "success" || !id) {
    const planning = name === "planreview" && needs.remediate?.result === "success";
    return ["", `${subject} did not complete${planning ? ", so remediation applied only the analysis findings" : ""}. ` +
      "Comment `/architecture-review` to run it again."];
  }
  const proposals = needs.proposals?.result === "success" ? needs.proposals.outputs || {} : {};
  const recommendation = Object.hasOwn(reviewRecommendations, proposals.recommendation) ? proposals.recommendation : null;
  const lines = ["", `${subject}${recommendation ? `: **${recommendation}**` : ""}. [Read the review](${url(id)}).`];
  const proposal = Number(proposals.comment_id);
  // In a planning run, remediation already applied the plan review's findings; a standalone review only advises.
  const applied = name === "planreview" && needs.remediate?.result === "success";
  if (applied) {
    lines.push("", recommendation === "APPROVE" ? "Nothing is left to remediate." :
      "Remediation applied its findings to the plan; any consequential choice among them is on the approval comment.");
    return lines;
  }
  if (name === "planreview") {
    if (recommendation !== "APPROVE") {
      lines.push("", "Apply its findings with `/speckit-plan [guidance]` before you approve; " +
        "replanning reviews the plan again and remediates the findings.");
    }
  } else if (proposals.remediable === "false") {
    lines.push("", "Its findings are remediated after `/speckit-implement`, when the review runs again.");
  } else if (proposal) {
    lines.push("", `Decide the remaining items in the [remediation proposal](${url(proposal)}): tick each item to apply, ` +
      `then tick ${applyBox}. The pipeline applies them, pushes, and reviews the result.`);
  }
  if (Number(proposals.questions)) lines.push("", "Answer its open questions with `/speckit-plan <decision>`.");
  if (!proposal && !Number(proposals.questions) && recommendation === "APPROVE") {
    lines.push("", "Nothing is left to remediate.");
  }
  return lines;
}

function runTable(entries, comments, repo, run) {
  const prefix = `https://github.com/${repo.owner}/${repo.repo}/commit/`;
  const commits = agentComments(comments, repo, run).map((entry) => {
    const match = (entry.body || "").match(commitNotice);
    return match?.[2].startsWith(prefix) ? { id: entry.id, sha: match[1], url: match[2] } : null;
  }).filter(Boolean);
  const own = entries.filter((entry) => runOf(entry.result) === run).sort((a, b) => a.comment.id - b.comment.id);
  if (!own.length) return [];
  let previous = 0;
  const rows = own.map(({ comment, result }) => {
    const pushed = commits.filter((entry) => entry.id > previous && entry.id < comment.id).at(-1);
    previous = comment.id;
    const state = ["analyze", "reanalyze"].includes(result.phase) ?
      `${outcome(result)} ${severities(result.findings)}` : `${outcome(result)} ${result.status}`;
    return `| ${phaseLabel(result)} | ${state} | ${result.summary ? cell(result.summary) : "—"} | ` +
      `${pushed ? `[\`${pushed.sha.slice(0, 7)}\`](${pushed.url})` : "—"} | [report](${comment.html_url}) |`;
  });
  return ["### This run", "", "| Phase | Result | Summary | Commit | Details |", "| --- | --- | --- | --- | --- |", ...rows];
}

function earlierRuns(entries, repo, run) {
  const runs = new Map();
  for (const entry of [...entries].sort((a, b) => a.comment.id - b.comment.id)) {
    if (runOf(entry.result) !== run) runs.set(runOf(entry.result), [...(runs.get(runOf(entry.result)) || []), entry]);
  }
  const lines = [...runs].reverse().slice(0, 10).map(([id, list]) => `- [Run ${id}](${runURL(repo, id)}): ` +
    list.map(({ comment, result }) => `[${phaseLabel(result)} ${outcome(result)}](${comment.html_url})`).join(" · "));
  return lines.length ? ["<details><summary>Earlier runs</summary>", "", ...lines, "", "</details>"] : [];
}

async function pullRequestState(github, repo, number) {
  let pr;
  try {
    ({ data: pr } = await github.rest.pulls.get({ ...repo, pull_number: number }));
  } catch (error) {
    if (error.status === 404) return null;
    throw error;
  }
  if (!managedPR(pr, repo)) return null;
  const comments = await github.paginate(github.rest.issues.listComments, { ...repo, issue_number: number, per_page: 100 });
  const entries = comments.map((comment) => ({ comment, result: parseResult(comment) })).filter((entry) => entry.result);
  return { pr, comments, entries, stages: current(entries) };
}

// A code phase hashes its worktree's documents into its result. The push step can skip the patch after the session
// ended, so a result that the branch does not match, from a run that pushed no commit, never reached the pull request.
async function lostPush(github, repo, pr, result, needs) {
  if (!pr || !codePhases.includes(result.phase)) return false;
  const job = { "remediate-review": "fix", "apply-review": "apply" }[result.phase] ?? result.phase;
  if (needs[job]?.outputs?.push_commit_sha) return false;
  // Unticked tasks do not change the document hashes, so a chunk that pushed nothing lost its work.
  if (result.status === "partial") return true;
  const { hashes } = await artifacts(github, repo, pr);
  return Object.entries(result.files).some(([name, hash]) => hashes[name] !== hash);
}

async function publishStatus(github, repo, number, title, sections) {
  for (const stale of await botComments(github, repo, number, (body) => body.includes(statusMarker))) {
    await github.rest.issues.deleteComment({ ...repo, comment_id: stale.id });
  }
  const body = [`## Spec Kit · ${title}`, "", ...sections.flatMap((section) => section.length ? [...section, ""] : []),
    statusMarker, ""];
  const { data } = await github.rest.issues.createComment({ ...repo, issue_number: number, body: body.join("\n") });
  return data;
}

// The latest review of the current commit gives the Review step its icon; an older review no longer counts.
// Before implementation the current commit holds only the plan, so its review is not the Review step.
function reviewIcon(state) {
  const entry = state?.stages.implement && latestReview(state.comments, state.pr.head.sha);
  return entry ? reviewRecommendations[entry.review.recommendation] : "○";
}

// The PR description tells a reader where the feature stands; a running phase marks its stage and resets later ones.
function featureStage(state, active) {
  const { stages } = state;
  const blocked = (names) => names.some((phase) => stages[phase]?.result.status === "blocked");
  const steps = [
    ["Specified", stages.clarify ? outcome(stages.clarify.result) : "⏳"],
    ["Planned", stages.reanalyze ? outcome(stages.reanalyze.result) : blocked(planning) ? "⛔" : "○"],
    ["Implemented", stages.implement ? outcome(stages.implement.result) : "○"],
    ["Reviewed", reviewIcon(state)],
  ];
  const at = { clarify: 0, plan: 1, planreview: 1, implement: 2, ...(stages.implement ? { review: 3, apply: 3 } : {}) }[active];
  if (at !== undefined) steps.forEach((step, index) => {
    if (index >= at) step[1] = index === at ? "⏳" : "○";
  });
  const focus = at ?? steps.findLastIndex(([, icon]) => icon !== "○");
  return steps.map(([name, icon], index) => (index === focus ? `**${name} ${icon}**` : `${name} ${icon}`)).join(" › ");
}

function maintainerCommands() {
  return [
    "## Maintainer commands", "",
    "Each command must start a new PR comment.", "",
    "- After the automatic clarification, review the specification and the clarification comment's recommended answers. " +
      "React with 👍 to accept them, or comment `/speckit-clarify <answer>` to choose another one. " +
      "Then comment `/speckit-plan [guidance]`. The pipeline plans, writes tasks, reviews the plan's architecture, " +
      "analyzes, and remediates the review and analysis findings on its own, then posts one approval comment " +
      "listing the API changes, ADRs, and consequential decisions with links to them.",
    "- React with 👍 to the approval comment to approve it, then comment `/speckit-implement [guidance]`. " +
      "The implementation runs in chunks of the phases in `tasks.md`, at most " + `${maxChunkTasks} tasks each. ` +
      `Each chunk pushes its commits, and the next one starts automatically, up to ${maxChunks} chunks per command. ` +
      "If the container tests then fail on the implementation's commit, a repair run starts automatically, " +
      `up to ${maxRepairs} times per command. Once they pass after the architecture review and its fixes, ` +
      "the pipeline marks the pull request ready for review and stops acting on it until it is a draft again.",
    "- `/speckit-plan <change>` revises the specification and design and replaces the approval comment.",
    "- `/speckit-clarify [focus]` revisits the specification. Once a plan exists, it also refreshes the plan " +
      "and the approval comment.",
    "- `/architecture-review [focus]` reviews the plan again before implementation, and the current commit after it. " +
      "A review after implementation posts a remediation proposal: tick the items to apply, then tick " +
      "**Apply the selected items**.",
    "- Submit a review whose summary starts with `/speckit-clarify` or `/speckit-plan` to apply its inline comments " +
      "in that phase.",
  ];
}

// PRs opened before the pipeline owned the commands carry the specify agent's copy, which goes stale.
function withoutAgentCommands(text) {
  const lines = text.split("\n");
  const start = lines.findIndex((line) => line.trim() === "## Maintainer commands");
  if (start < 0) return text;
  let end = start + 1;
  while (end < lines.length && !/^(## |> Generated by |<!--)/.test(lines[end])) end++;
  return [...lines.slice(0, start), ...lines.slice(end)].join("\n");
}

// Only this block of the description is the pipeline's; the agent-written summary and links stay as they are.
async function publishSection(github, repo, pr, line) {
  const [open, close] = sectionMarkers;
  const section = [open, "## Feature stage", "", line, "", ...maintainerCommands(), close].join("\n");
  const body = pr.body || "";
  const start = body.indexOf(open);
  const end = start >= 0 ? body.indexOf(close, start) : -1;
  let next;
  if (end >= 0) {
    next = withoutAgentCommands(body.slice(0, start)) + section + withoutAgentCommands(body.slice(end + close.length));
  } else {
    const rest = withoutAgentCommands(body);
    const lines = rest.split("\n");
    const links = lines.findIndex((entry) => entry.startsWith("Related issue: "));
    next = links >= 0 ? [...lines.slice(0, links), section, "", ...lines.slice(links)].join("\n") :
      rest.trim() ? `${rest.trimEnd()}\n\n${section}\n` : `${section}\n`;
  }
  if (next !== body) await github.rest.pulls.update({ ...repo, pull_number: pr.number, body: next });
}

// The status comment replaces itself on every run, so the PR always ends with one summary of the phase and the next step.
async function announce({ github, context, needs }) {
  retryReads(github);
  const { repo } = context;
  const created = Number(needs.specify?.outputs?.created_pr_number);
  const number = created || Number(needs.route?.outputs?.pr);
  const action = created ? "clarify" : needs.route?.outputs?.action;
  if (!running[action] || !number || !await authorized(github, context, needs.route)) return null;
  const state = await pullRequestState(github, repo, number);
  if (state) {
    await migrateTitle(github, repo, state.pr);
    await publishSection(github, repo, state.pr, featureStage(state, action));
  }
  const approve = action === "implement" || state?.stages.implement ? "✅" : "○";
  const active = action === "apply" ? "apply-review" : ["review", "planreview"].includes(action) ? undefined : action;
  const repair = Number(needs.route?.outputs?.validation);
  if (repair) {
    return publishStatus(github, repo, number,
      `⏳ Repairing container test failures (round ${needs.route.outputs.round} of ${maxRepairs})`, [
        state ? [progress(state.stages, { active, approve, review: reviewIcon(state) })] : [], [
        `Started by the failed [container test run](${runURL(repo, repair)}). ` +
          `Follow the [workflow run](${runURL(repo, context.runId)}).`,
      ]]);
  }
  const chunk = Number(needs.route?.outputs?.chunk);
  if (chunk) {
    return publishStatus(github, repo, number, `⏳ Implementing chunk ${chunk} of up to ${maxChunks}`, [
      state ? [progress(state.stages, { active, approve, review: reviewIcon(state) })] : [], [
        "Started automatically after the previous chunk pushed its commits. " +
          `Follow the [workflow run](${runURL(repo, context.runId)}). Commands posted now wait until this run finishes.`,
      ]]);
  }
  // Runs queue per triggering issue or PR number, so only a run started on this PR holds back its later commands.
  const queued = [context.payload.pull_request?.number, context.payload.issue?.number].includes(number);
  return publishStatus(github, repo, number, `⏳ ${running[action]}`, [
    state ? [progress(state.stages, { active, approve, review: action === "review" ? "⏳" : reviewIcon(state) })] : [], [
    `Started by \`${context.actor}\`. Follow the [workflow run](${runURL(repo, context.runId)}).` +
      (queued ? " Commands posted now wait until this run finishes." : ""),
  ]]);
}

// Pull requests opened under the earlier prefix would otherwise lose their phases' pushes.
async function migrateTitle(github, repo, pr) {
  if (!pr.title?.startsWith(legacyTitlePrefix)) return;
  await github.rest.pulls.update({ ...repo, pull_number: pr.number, title: titlePrefix + pr.title.slice(legacyTitlePrefix.length) });
}

async function readiness(github, repo, state, stage) {
  try {
    const { feature } = await artifacts(github, repo, state.pr);
    const record = await approval(github, repo, state.pr, feature, stage.comment, state.entries);
    const approvers = record.approvers.map((entry) => `\`${entry.login}\``).join(", ");
    return {
      icon: "✅", title: "✅ Ready to implement",
      lines: [`${record.items ? `Approved by ${approvers}. ` : "Nothing needs sign-off. "}` +
        "Comment `/speckit-implement` to start implementation."],
    };
  } catch (error) {
    return {
      icon: "🖐", title: "🖐 Waiting for sign-off",
      lines: [quoted(error.message), "", "Then comment `/speckit-implement`."],
    };
  }
}

async function report({ github, context, needs }) {
  retryReads(github);
  const { repo } = context;
  const route = needs.route || {};
  if (route.result === "success" && route.outputs?.action === "noop") return null;
  if (!await authorized(github, context, route)) return null;
  const number = Number(needs.specify?.outputs?.created_pr_number) || Number(route.outputs?.pr) ||
    context.payload.pull_request?.number || context.payload.issue?.number;
  if (!number) return null;
  const run = String(context.runId);
  const state = await pullRequestState(github, repo, number);
  const entries = state?.entries || [];
  const [last] = entries.filter((entry) => runOf(entry.result) === run).sort((a, b) => b.comment.id - a.comment.id);
  const jobs = Object.entries(needs).filter(([name]) => pipeline.includes(name))
    .sort(([a], [b]) => pipeline.indexOf(a) - pipeline.indexOf(b));
  // A failed plan review leaves the plan itself intact, so it is reported under the next step instead.
  const stopping = jobs.filter(([name]) => name !== "planreview");
  const error = stopping.find(([, job]) => job.result === "failure" && job.outputs?.error);
  const failed = stopping.find(([, job]) => job.result === "failure");
  // A phase that ran without publishing, such as one that exhausted its model budget or was cancelled.
  const published = new Set(entries.filter((entry) => runOf(entry.result) === run).map((entry) => entry.result.phase));
  const jobPhase = (name) => ({ fix: "remediate-review", apply: "apply-review" })[name] ?? name;
  const silent = !failed && jobs.find(([name, job]) => phases.includes(jobPhase(name)) &&
    ["success", "cancelled"].includes(job.result) && !published.has(jobPhase(name)));
  const stages = state?.stages || {};
  const tip = stages[phases.filter((phase) => stages[phase]).at(-1)];
  // A failed job without its own result must not be explained by a blocker from an earlier run.
  const stopped = [last, failed || silent ? null : tip].find((entry) => entry?.result.status === "blocked");
  // An unreadable branch must not hide the outcome this run already has, so the check only adds a note.
  let unpushed = false, unchecked;
  try {
    unpushed = last && await lostPush(github, repo, state.pr, last.result, needs);
  } catch (lookup) {
    unchecked = lookup.message;
  }
  const rejected = failed && ["implement", "fix", "apply"].includes(failed[0]) &&
    (await failedJobs(github, repo, run)).find((job) => job.name === `${failed[0]} / detection`);
  const reanalysis = stages.reanalyze && !stages.implement ? stages.reanalyze : null;
  const findings = reanalysis ? reanalysis.result.findings.filter((finding) => blocking.includes(finding.severity)) : [];
  const details = (entry) => `Details: [${entry.result.phase} report](${entry.comment.html_url})`;
  let title, lines;
  // Implementation starts only after the approval gate passes.
  let approve = route.outputs?.action === "implement" || stages.implement ? "✅" : undefined;
  if (error) {
    title = `⛔ Stopped in \`${error[0]}\``;
    lines = [quoted(error[1].outputs.error)];
  } else if (route.outputs?.action === "exhausted") {
    const tests = Number(route.outputs.validation);
    title = `⛔ Container tests are still red after ${maxRepairs} repairs`;
    lines = [
      `The [container test run](${runURL(repo, tests)}) on the last repair's commit failed in:`, "",
      ...(await failedJobs(github, repo, tests)).map((job) => `- [${cell(job.name)}](${job.url})`), "",
      `Fix the failures, or comment \`/speckit-implement\` to allow up to ${maxRepairs} more repair runs.`,
    ];
  } else if (rejected) {
    title = `⛔ Threat detection rejected ${labels[jobPhase(failed[0])]}`;
    lines = [
      `The [threat detection job](${rejected.url}) flagged this run's changes, so none of them reached the pull request, ` +
        "including the phase report. The job's log gives the reasons. Commits that earlier runs pushed stay on the branch.",
      "", `Review the flagged change in the [workflow run](${runURL(repo, run)}). ` +
        (failed[0] === "implement" ? "Then comment `/speckit-implement` to run it again from the current commit." :
          "Then comment `/architecture-review` to review the current commit again."),
    ];
  } else if (unpushed) {
    title = `⛔ ${phaseLabel(last.result)} pushed nothing`;
    lines = [
      "Its work is not on the pull request: the branch does not match the documents in its result, " +
        "and the run pushed no commit. The push step rejects the whole patch when one commit touches a file " +
        "outside the phase's allowed files, for example after a merge of the default branch brings in its `.github/` changes.",
      "", `Check the \`safe_outputs\` job of the [workflow run](${runURL(repo, run)}) for the reason. ` +
        "If the branch is behind the default branch, update it.", "",
      reviewPhases.includes(last.result.phase) ?
        "Then comment `/architecture-review` to review the current commit again." :
        "Then comment `/speckit-implement` to run the phase again from the current commit.", "",
      details(last),
    ];
  } else if (stopped) {
    title = `⛔ ${phaseLabel(stopped.result)} is blocked`;
    lines = [
      quoted(stopped.result.next_step || "Read the phase report."), "",
      stopped.result.phase === "implement" ? "Then comment `/speckit-implement` to resume." :
        reviewPhases.includes(stopped.result.phase) ? "Then comment `/architecture-review` to review the current commit again." :
          "Then comment `/speckit-plan <decision>`, or `/speckit-clarify <change>` to change the specification.", "",
      details(stopped),
    ];
  } else if (failed) {
    title = `⛔ \`${failed[0]}\` failed`;
    lines = [reviewJobs.includes(failed[0]) ?
      "The architecture review step failed before publishing. Check the workflow run, then comment `/architecture-review` to run it again." :
      "The job failed before publishing a result. Check the workflow run, then repeat the command."];
  } else if (silent) {
    title = `⛔ \`${silent[0]}\` published no result`;
    lines = ["The phase ended without publishing its report. It may still have pushed a commit: " +
      "check the pull request's commits and the workflow run, then repeat the command."];
  } else if (route.outputs?.action === "ready" && state.pr.head.sha !== route.outputs.head) {
    title = "⏸ New commit since the tested one";
    lines = [
      `The [container tests](${runURL(repo, Number(route.outputs.tests))}) passed on ` +
        `\`${String(route.outputs.head).slice(0, 7)}\`, but the pull request now ends at \`${state.pr.head.sha.slice(0, 7)}\`. ` +
        "It stays a draft until the container tests pass on the new commit.",
    ];
  } else if (route.outputs?.action === "ready") {
    const tests = runURL(repo, Number(route.outputs.tests));
    try {
      await markReady(github, state.pr);
      title = "✅ Ready for review";
      lines = [
        `The [container tests](${tests}) passed on \`${state.pr.head.sha.slice(0, 7)}\`, the last commit of the pipeline's ` +
          "implementation and review fixes, so the pull request is now ready for review.",
        "", "The pipeline acts only on draft pull requests. Convert this one back to a draft to use its commands again.",
      ];
    } catch (error) {
      title = "⛔ Could not mark the pull request ready for review";
      lines = [quoted(error.message), "", `The [container tests](${tests}) passed. Mark the pull request ready for review yourself.`];
    }
  } else if (stages.implement?.result.status === "partial") {
    const done = stages.implement.result.chunk;
    const next = Number(needs.continue?.outputs?.chunk);
    const { feature, files } = await artifacts(github, repo, state.pr);
    const tasks = [...taskStates(files[`${feature}/tasks.md`]).values()];
    const count = `${tasks.filter(Boolean).length} of ${tasks.length} tasks are done`;
    if (needs.continue?.result === "success" && next) {
      title = `⏩ Implementing, chunk ${next} is queued`;
      lines = [`Chunk ${done} is on the pull request, and ${count}. Chunk ${next} starts automatically in a new workflow run.`];
    } else if (done >= maxChunks) {
      title = `⏸ Implementation paused after ${maxChunks} chunks`;
      lines = [`Chunk ${done} is on the pull request, and ${count}.`, "",
        `Comment \`/speckit-implement\` to continue from the current commit with up to ${maxChunks} more chunks.`];
    } else {
      title = `⏸ Implementation paused after chunk ${done}`;
      lines = [`Chunk ${done} is on the pull request, and ${count}, but the next chunk did not start.`, "",
        "Comment `/speckit-implement` to continue from the current commit."];
    }
    lines.push("", details(stages.implement));
  } else if (findings.length) {
    title = `⚠️ ${findings.length} blocking finding${findings.length === 1 ? "" : "s"}`;
    lines = [
      "**Implementation is blocked:** reanalysis still reports these findings.", "",
      ...findings.slice(0, 10).map((finding) =>
        `- **${finding.severity}** \`${quoted(finding.location)}\`: ${quoted(finding.summary)}`),
      "", "Comment `/speckit-plan` to remediate them. Add guidance after the command to steer the fix.", "",
      details(reanalysis),
    ];
  } else if (stages.implement?.result.status === "complete") {
    title = "✅ Implementation complete";
    approve = "✅";
    lines = [
      "Container tests run on the pushed commit. If they fail, a repair run starts automatically, " +
        `up to ${maxRepairs} times after each \`/speckit-implement\`.`,
      "When they pass after the architecture review, the pipeline marks the pull request ready for review.", "",
      details(stages.implement),
    ];
  } else if (reanalysis) {
    ({ title, lines, icon: approve } = await readiness(github, repo, state, reanalysis));
  } else if (stages.clarify?.result.status === "waiting") {
    title = "⏸ Waiting for your answers";
    lines = ["Answer the questions with `/speckit-clarify <answers>`.", "", details(stages.clarify)];
  } else if (stages.clarify && !stages.plan) {
    title = "👀 Specification ready for review";
    const answers = stages.clarify.result.clarifications?.length || 0;
    const [card] = state.comments.filter((entry) => pipelineBot(entry.user) && clarificationMarker.test(entry.body || "") &&
      !(entry.body || "").includes("<!-- gh-aw-agentic-workflow:")).sort((a, b) => b.id - a.id);
    lines = [
      answers && card ?
        `Review \`${stages.clarify.result.feature}/spec.md\` and the ` +
          `${answers === 1 ? "1 recommended answer" : `${answers} recommended answers`} in the ` +
          `[clarification comment](${card.html_url}): react with 👍 to accept ${answers === 1 ? "it" : "them"}, ` +
          "then comment `/speckit-plan [guidance]`. To choose another answer, comment `/speckit-clarify <answer>`." :
        `Review \`${stages.clarify.result.feature}/spec.md\`, then comment \`/speckit-plan [guidance]\` to plan, ` +
          "or `/speckit-clarify <change>` to revise the specification.",
      "", details(stages.clarify),
    ];
  } else {
    title = "Waiting for a command";
    lines = ["Comment `/speckit-plan [guidance]` to continue the pipeline."];
  }
  if (!error && !failed && !stopped && !unpushed && !rejected) lines.push(...reviewLines(needs, repo, number));
  if (unchecked) {
    lines.push("", `Could not check whether this run's work reached the pull request: ${unchecked}. ` +
      "Compare the pull request's commits with the phase report.");
  }
  const data = await publishStatus(github, repo, number, title, [
    state ? [progress(stages, { approve, review: reviewIcon(state) })] : [],
    ["### Next step", "", ...lines],
    runTable(entries, state?.comments || [], repo, run),
    earlierRuns(entries, repo, run),
    [`[Workflow run](${runURL(repo, run)})`],
  ]);
  if (state) await publishSection(github, repo, state.pr, featureStage(state));
  // The status comment now summarizes this run, so its agent comments are folded but stay readable and parseable.
  const unfolded = [];
  for (const entry of agentComments(state?.comments || [], repo, run)) {
    try {
      await github.graphql(
        "mutation($id: ID!) { minimizeComment(input: {subjectId: $id, classifier: OUTDATED}) { clientMutationId } }",
        { id: entry.node_id },
      );
    } catch (error) {
      unfolded.push(`${entry.html_url}: ${error.message}`);
    }
  }
  if (unfolded.length) throw new Error(`Status published, but these agent comments stay unfolded: ${unfolded.join("; ")}`);
  return data;
}

function localFile(name) {
  let current = process.cwd();
  for (const component of name.split("/")) {
    current = path.join(current, component);
    if (fs.lstatSync(current).isSymbolicLink()) throw new Error(`Symlink is not an artifact: ${name}`);
  }
  return fs.readFileSync(current, "utf8");
}

function writeResult() {
  const context = JSON.parse(fs.readFileSync(`${directory}/context.json`, "utf8"));
  const draft = JSON.parse(fs.readFileSync(`${directory}/result.json`, "utf8"));
  const feature = featurePath(JSON.parse(localFile(".specify/feature.json")).feature_directory);
  if (feature !== context.feature) throw new Error("Worker changed the active feature");
  const files = {};
  for (const name of documents) {
    const file = `${feature}/${name}`;
    if (fs.existsSync(file)) files[file] = localFile(file);
  }
  if (!files[`${feature}/spec.md`]) throw new Error("Feature specification is missing");
  const chunk = context.phase === "implement" && !context.validation ? context.chunk : undefined;
  if (draft.status === "partial" && !chunk) throw new Error("Only an implementation chunk reports partial");
  const states = taskStates(files[`${feature}/tasks.md`]);
  if (chunk && ["complete", "partial"].includes(draft.status)) {
    const beyond = chunk.later.filter((id) => states.get(id));
    if (beyond.length) throw new Error(`Tasks outside this chunk are ticked: ${beyond.join(", ")}. Leave them to the next chunk`);
  }
  if (draft.status === "partial") {
    if (!chunk.later.length) throw new Error("The last chunk reports complete or blocked, not partial");
    const done = chunk.tasks.filter((id) => states.get(id));
    const overtime = Date.now() - Date.parse(chunk.started) >= chunkMinutes * 60000;
    if (!done.length || (done.length < chunk.tasks.length && !overtime)) {
      throw new Error(`A partial chunk completes all of its tasks, or at least one after ${chunkMinutes} minutes`);
    }
    if (!/^[0-9a-f]{40}$/.test(context.head)) throw new Error("Invalid chunk head");
    if (execFileSync("git", ["rev-list", "--count", `${context.head}..HEAD`], { encoding: "utf8" }).trim() === "0") {
      throw new Error("A partial chunk commits its work");
    }
  }
  if (codePhases.includes(context.phase) && ["complete", "partial"].includes(draft.status)) {
    if (context.validation && !/^[0-9a-f]{40}$/.test(context.head)) throw new Error("Invalid repair head");
    // CI only reruns on a new commit, so a repair that changes nothing must hand the failure to the maintainer.
    if (context.validation && execFileSync("git", ["rev-list", "--count", `${context.head}..HEAD`], { encoding: "utf8" }).trim() === "0") {
      throw new Error("A repair that commits nothing must report blocked with the failure it could not fix");
    }
    if ((draft.status === "complete" && [...states.values()].includes(false)) ||
        !draft.checks?.includes("just check") ||
        !draft.checks.some((command) => /^just (test[\w-]*|web-test|cdk-test|verify)(\s|$)/.test(command))) {
      throw new Error("Implementation requires completed tasks, just check, and matching test suites");
    }
  }
  if (draft.status === "blocked" && (typeof draft.next_step !== "string" || !draft.next_step.trim())) {
    throw new Error("A blocked result must state the maintainer's next step");
  }
  // The status comment shows the next step verbatim, so it must stay a short list a maintainer can act on.
  const steps = draft.status === "blocked" ? draft.next_step.trim().split("\n") : [];
  if (steps.length > 5 || steps.some((step) => !/^\d+\. \S/.test(step) || step.length > 300)) {
    throw new Error("The next step must be a numbered list of at most 5 actions, one line of at most 300 characters each");
  }
  const analysis = ["analyze", "reanalyze"].includes(context.phase);
  if (analysis && !Array.isArray(draft.approvals)) {
    throw new Error("An analysis must list its approval items, even when there are none");
  }
  if (context.phase === "clarify" && !Array.isArray(draft.clarifications)) {
    throw new Error("A clarification must list the questions it answered, even when there are none");
  }
  const clarifications = context.phase === "clarify" ? draft.clarifications.map((item) => ({
    question: item?.question, answer: item?.answer, location: item?.location,
    alternatives: Array.isArray(item?.alternatives) ?
      item.alternatives.map((entry) => ({ option: entry?.option, location: entry?.location })) : item?.alternatives,
  })) : [];
  for (const item of clarifications) {
    for (const entry of [item, ...(Array.isArray(item.alternatives) ? item.alternatives : [])]) {
      const { path: name, end } = approvalLocation(entry.location);
      if (!name.startsWith(`${feature}/`)) throw new Error(`Clarification locations must be inside ${feature}/: ${entry.location}`);
      if (!fs.existsSync(name) || localFile(name).split("\n").length < end) {
        throw new Error(`Clarification location does not exist: ${entry.location}`);
      }
    }
  }
  const approvals = analysis ? draft.approvals.map((item) => ({
    kind: item?.kind, title: item?.title, location: item?.location,
  })) : [];
  for (const item of approvals) {
    const { path: name, end } = approvalLocation(item.location);
    if (!fs.existsSync(name) || localFile(name).split("\n").length < end) {
      throw new Error(`Approval item location does not exist: ${item.location}`);
    }
  }
  if (typeof draft.summary !== "string" || !draft.summary.trim()) throw new Error("A one-line phase summary is required");
  const result = validateResult({
    phase: context.phase, run: context.run, feature, files: artifactHashes(files),
    status: draft.status, findings: draft.findings, questions: draft.questions,
    answer_id: context.answer?.id || context.previous?.answer_id || 0,
    summary: draft.summary.trim(),
    ...(context.phase === "remediate" && context.review?.id ? { review: context.review.id } : {}),
    ...(context.validation ? { repair: context.validation.round } : {}),
    ...(chunk ? { chunk: chunk.index } : {}),
    ...(analysis ? { approvals } : {}),
    ...(context.phase === "clarify" ? { clarifications } : {}),
    ...(draft.status === "blocked" ? { next_step: draft.next_step } : {}),
  });
  if (typeof draft.report !== "string" || !draft.report.trim()) throw new Error("A phase report is required");
  if ([draft.report, result.summary].some((text) => text.includes(marker))) {
    throw new Error("A phase report must not contain a result marker");
  }
  // The status comment carries the outcome; the full report and its result stay folded for reference.
  fs.writeFileSync(`${directory}/comment.md`,
    [
      `**Spec Kit ${context.phase}: ${result.status}.** ${result.summary}`, "",
      `<details><summary>Full ${context.phase} report</summary>`, "", draft.report, "",
      marker, "```json", JSON.stringify(result, null, 2), "```", "", "</details>", "",
    ].join("\n"));
}

function selectFeature() {
  const context = JSON.parse(fs.readFileSync(`${directory}/context.json`, "utf8"));
  const feature = featurePath(context.feature);
  localFile(`${feature}/spec.md`);
  const { O_WRONLY, O_CREAT, O_NOFOLLOW } = fs.constants;
  if (!O_NOFOLLOW) throw new Error("Symlink-safe feature pointer writes are unsupported");
  if (fs.lstatSync(".specify").isSymbolicLink()) throw new Error("Feature pointer must not be a symlink");
  let pointer;
  try {
    pointer = fs.openSync(".specify/feature.json", O_WRONLY | O_CREAT | O_NOFOLLOW);
  } catch (error) {
    if (error.code === "ELOOP") throw new Error("Feature pointer must not be a symlink");
    throw error;
  }
  try {
    if (!fs.fstatSync(pointer).isFile()) throw new Error("Feature pointer must be a regular file");
    fs.ftruncateSync(pointer);
    fs.writeFileSync(pointer, `${JSON.stringify({ feature_directory: feature })}\n`);
  } finally {
    fs.closeSync(pointer);
  }
}

module.exports = {
  artifactHashes, parseCommand, parseResult, route, requireResult, prepare, verify, publishApprovals, publishClarifications,
  announce, report,
  continuesToPlan, managedPR, validateReviewState, parseReview, latestReview, parseProposal, publishProposals,
  remediable, reviewDimensions, testTarget, dispatchTests, retryReads, pipelineBot, nextChunk, chunkTarget, dispatchChunk,
};

if (require.main === module) {
  if (process.argv[2] === "select-feature") {
    selectFeature();
  } else if (process.argv[2] === "result") {
    writeResult();
  } else {
    throw new Error("Expected result or select-feature command");
  }
}
