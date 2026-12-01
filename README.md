# Quecto Harness

A local coding agent that talks to a model server you host. One Go binary with the
web UI compiled in. The transcript, the tools and the state stay on your machine.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/harness-dark-5.png">
  <img alt="A session with a reply on the left and a diagram the agent wrote, drawn in the files panel on the right" src="docs/screenshots/harness-light-5.png">
</picture>

More screenshots at [quecto.jgulfo.com/harness](https://quecto.jgulfo.com/harness).

## Run

You need a reachable model server: a `llama-server`, a llama.cpp router, or anything
that speaks the OpenAI chat API. The harness works out which on the first request.

```sh
make build
./quecto-harness
```

It binds `127.0.0.1:7331`, prints a URL carrying a session token and opens a
browser at it. The token is the only access control, so keep the bind on
loopback.

```
--listen host:port   Bind elsewhere, for this process only
--no-open            Do not open a browser after binding
--home dir           State directory, default ~/.quecto-harness

quecto-harness open                Open the browser at the saved URL
quecto-harness service install     Write and load the launchd or systemd unit
quecto-harness service uninstall   Unload and remove it
quecto-harness service status      Report unit presence, run state, URL
quecto-harness version             Print version, commit, Go version
```

The first run writes `~/.quecto-harness/config.json`. The setup screen asks for
one agent: name it, give it the server address and pick a model. Add your
project folders in settings, or edit that file. File tools work in the
conversation's folder and any other folder you grant it access to. Every write
and every command is asked about until you change the permission mode to
`allowlist` or `full`.

Configuration, the allowlist, sessions and logs live under `~/.quecto-harness`.

A conversation started without a project works in a folder the harness makes
for it, under `scratch-workspaces` in the platform's data folder:

- macOS: `~/Library/Application Support/Quecto Harness/scratch-workspaces`
- Linux: `$XDG_DATA_HOME/quecto-harness/scratch-workspaces`, by default
  `~/.local/share/quecto-harness/scratch-workspaces`

With `$QUECTO_HARNESS_HOME` or `--home` set to a folder, they live beside it in
`<folder>.scratch-workspaces`. Deleting `~/.quecto-harness` does not delete
them. To back them up, copy that folder while the harness is stopped.
Moving a conversation from one of these folders into a project copies its
files there after the turn. Existing files in the project stay in place.

On macOS and Linux the harness never deletes one of these folders. Once no
conversation needs it, the folder is moved to the trash of its own volume:
`~/.Trash`, or `.Trashes/<uid>` at the top of another volume, on macOS, and the
freedesktop trash on Linux. A folder whose files a move copied into a project
goes there seven days after the copy, while its files still match their copies.
On a volume with no trash the harness can use, the folder stays where it is.

## Features

- **Agents.** Each conversation keeps its selected agent. A default agent
  answers new conversations. Each agent has its own address, key,
  protocol (llama.cpp, OpenAI chat or OpenAI responses),
  model, reasoning effort, sampling, context and instructions. Picking a model
  loads nothing: it loads on the first message that needs it.
- **Plan and execute.** In plan mode the agent reads, searches and asks, then
  submits a plan. The card offers to approve it and switch to execute, or to
  keep planning. Project changes begin after approval.
- **Tools.** `read`, `grep`, `write`, `edit`, `bash`,
  `todo_write`, `ask_user_question`, `web_search`, `subagent` and `send_message`,
  plus `write_plan` and `exit_plan_mode`, which run in plan mode alone.
- **Routines.** Settings schedules a prompt in a registered project. Each run opens
  a conversation in the working folder, including uncommitted changes. Leave the
  server running or install the user service. Schedules use server local time,
  with `@once YYYY-MM-DDTHH:MM` for a single run. A one-time routine pauses
  after its scheduled occurrence. Recurring schedules accept five cron fields,
  `@hourly`, `@daily` or a duration such as `@every 2h`.
  After downtime the latest occurrence in the past seven days runs once by
  default. Choose Skip for work that only makes sense at its scheduled time.
  Open Routines for unread results, failures and pending approvals.
  In a project conversation, ask to schedule a task and confirm the schedule with
  Create routine. Each proposal needs confirmation, including in Full auto.
  Use Settings to edit, pause or delete a routine. Routine runs cannot propose
  other routines. Bash and enabled MCP servers retain the rights of their processes.
- **Permissions.** The card offers Allow once, Allow always and Deny, the
  denial carrying an optional reason back to the model. An always on a shell
  command writes its prefix to the project's allowlist, and a command with a
  shell operator is asked even when its prefix is listed.
- **Delegation.** `subagent` starts a subagent run on a named agent, hands it
  the task and carries on while it works; `send_message` reaches it. Runs go
  one level deep, ask the person nothing, and report to their launcher. An
  agent names the agents it may hand work to, and its concurrency bounds the
  runs it answers at once.
- **Web search.** `web_search` asks the provider named in settings, Exa being
  the first. A query leaves the machine and the call is billed, so in ask mode
  each search is asked.
- **Memory.** Notes in `~/.quecto-harness/memory.md`, edited in Settings > Memory, start
  every new conversation. The model can add or remove one when asked. Ask and allowlist confirm each; full auto
  does not.
- **Routines.** A prompt that runs daily, on weekdays, weekly or once, in the time zone
  of the browser that made it, or the server's for one a conversation proposed, as a new
  conversation in a project. Each run works in the permission mode set for the routine:
  ask, allowlist or full auto. Runs happen only while the harness is running.
- **MCP tools.** Servers in `~/.quecto-harness/mcp.json`, in the `mcpServers` shape
  their READMEs give, offer their tools to every agent. Settings > Tools opens a dialog
  to add and test them and to set which tools are offered and which run without asking. A server starts with the first turn that needs it, and each
  call is shown before it runs unless its tool is allowed.
- **Attachments.** A message can carry files picked from the host and text
  pasted from anywhere; an image goes to the model as data.
- **Context.** The meter shows how full the window is. Past the threshold the
  session compacts itself into a summary, and a compact can also be run by
  hand on an idle session. Any message can be resent from where it stands in
  the transcript, and a message sent while a turn is running is folded into
  the next step of it.
- **Transcript and changes.** Replies render as markdown with highlighted code
  and TeX, and an SVG figure or HTML page the agent writes shows in the page.
  The changes panel lists the files the session has written, each as a diff
  against what it held before.

## Build from source

Needs Go 1.25 and Node. `make build` runs the Vite build into
`internal/web/dist` and then the binary that embeds it, in that order: editing
anything under `web/` without rebuilding the UI leaves the previous page
compiled in. `make check` runs gofmt, vet and the race tests.

For UI work, run `make run` for a backend-only binary and `npm run dev` in
`web/`, which serves the page on Vite's port and proxies `/api` to the harness.

`make desktop` wraps the same binary in a macOS app and packs it into a DMG
under `desktop/dist`. The app is ad-hoc signed, so another Mac asks for approval
under Privacy & Security the first time it opens.

## License

MIT, in `LICENSE`. The embedded Poppins typeface is under the SIL Open Font
License 1.1, in `NOTICE`.
