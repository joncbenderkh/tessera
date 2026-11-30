# Issue tracker: itsaplan

Issues for this repo live in itsaplan, the self-hosted tracker, as the
project `TESS`, reached through the `itsaplan` MCP server (web UI
`http://localhost:23001`, through the `itsaplan-tunnel` user unit).
GitHub hosts the code, branches, PRs and CI only: never open GitHub
issues for this repo. If the MCP server is unreachable, check the
`itsaplan-tunnel` unit; do not fall back to GitHub.

## Conventions

- **Ids**: an issue is written `TESS-<n>`. Most tools take the issue's
  internal numeric id, which `get_issue_by_number` returns. Column,
  type, label and user ids come from `get_project` (`projectKey: "TESS"`);
  never guess them.
- **Read an issue**: `get_issue_by_number` with `projectKey: "TESS"` and
  `sequenceNumber: <n>`. Its `links` hold blockers and related issues.
- **Create an issue**: `create_issue` in `TESS`, with a `typeId`
  (Feature, Bug, Task, Tech debt, Research). New issues go to the
  column whose `stateType` is `backlog`.
- **List issues**: `list_issues` with `projectKey: "TESS"`, filtered by
  `columnId`, `labelIds`, `parentId` or `blocked`. Open means a column
  whose `stateType` is neither `completed` nor `canceled`.
- **Sub-issue**: set `parentId` on `create_issue` or `update_issue`.
- **Blocking and related**: `execute_write` with the `link_issues`
  tool, `{issueId, targetIssueId, kind}`, `kind` being `blocks` or
  `relates`; never a "Depends on" line. A blocker shows in the
  blocked issue's `links` as `kind: "blocks"`, `direction: "inward"`.
  An issue is unblocked when every such blocker is in a `completed` or
  `canceled` column.
- **Comment**: `add_comment`. Short, plain sentences: no file paths or
  code.
- **Labels**: `update_issue` with `labelIds`, which replaces them all.
- **State**: select columns by `stateType`, never by name. Starting
  work: move the issue to the `started` column and assign it to
  yourself (`get_current_user`) before creating the worktree. After
  its PR merges: the `completed` column; abandoned: `canceled`. Never
  leave a stopped issue in `started`.
- **Close**: comment with the reason if part was not done, then move it
  to `completed` or `canceled`.
- **Branches and PRs**: name the branch `tess-<n>-short-name`; the PR
  body says `Implements [TESS-<n>](http://localhost:23001/joncbender/issue/TESS-<n>)`.
  GitHub closing keywords do nothing here; leave them out.

## Pull requests as a triage surface

**PRs as a request surface: no.** _(Set to `yes` if this repo treats
external PRs as feature requests; `/triage` reads this flag.)_

## When a skill says "publish to the issue tracker"

Create an itsaplan issue in `TESS`, as in **Create an issue** above.

## When a skill says "fetch the relevant ticket"

Read it as in **Read an issue** above.

## Wayfinding operations

Used by `/wayfinder`. The **map** is a single issue with **child**
issues as tickets.

- **Map**: an issue labelled `wayfinder:map`, holding the Notes /
  Decisions-so-far / Fog body in its description. Create the
  `wayfinder:*` labels in `TESS` the first time they are needed.
- **Child ticket**: an issue whose `parentId` is the map, labelled
  `wayfinder:<type>` (`research`/`prototype`/`grilling`/`task`).
- **Blocking**: see **Blocking and related** above.
- **Frontier query**: `list_issues` with `parentId: <map id>` and
  `sort: "position"`; keep the open ones with no assignee and no open
  blocker (from each one's `links`); the first wins.
- **Claim**: assign it to yourself and move it to the `started` column,
  the session's first write.
- **Resolve**: `add_comment` with the answer, move it to `completed`,
  then append a context pointer (gist + `TESS-<n>`) to the map's
  Decisions-so-far.
