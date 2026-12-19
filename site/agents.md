# Set up ORC

You are a coding agent, and the user asked you to set up ORC, the Open Runtime for Creatives.
ORC describes a creative project (characters, copy, assets, the ads and store images it ships)
as YAML files in a directory. Its CLI, `orc`, validates the project, plans what changed, builds
only that, checks the results against each channel's specs, and publishes them.

Follow the steps below in order. Each one is safe to run again. Where a step says to ask, ask
the user and wait for the answer. When you finish, tell the user what you did and what is next
(step 5).

You need a shell on the user's machine. If you have none, as in a chat app, stop. Tell the user
that ORC runs locally, and that they should paste the same request into a coding agent with a
terminal, such as Claude Code, Codex or Cursor, or set it up by hand:
https://opencreativeruntime.com

## 1. Install orc

Run `orc --version`. If it prints a version, go to step 2.

Otherwise install it:

```sh
curl -fsSL https://opencreativeruntime.com/install.sh | sh
```

The script downloads the latest release for this OS and CPU from
https://github.com/layerai/orc/releases, checks it against the release's checksums, and puts
the one binary in `~/.local/bin`. It needs no root and no toolchain. If the user's agent rules
say to show scripts before running them, fetch it and show it first.

If `~/.local/bin` is not on `PATH`, use `~/.local/bin/orc` for the rest of this session, and
offer to add `export PATH="$HOME/.local/bin:$PATH"` to the user's shell profile. Edit the
profile only if they say yes.

Other ways: `brew install layerai/tap/orc` (Homebrew asks the user to trust the tap first, so
ask them before you run `brew trust layerai/tap`), or, with Go 1.27 or newer,
`go install github.com/layerai/orc/cmd/orc@latest`. Do not install a toolchain without asking.

On Windows, download the zip for the machine from the releases page, or use WSL.

## 2. Learn the rules

https://opencreativeruntime.com/skill.md holds the rules for editing an ORC project and running
its commands. Read it now, and follow it for all ORC work.

Keep it for later sessions as well:

- Claude Code: `mkdir -p ~/.claude/skills/orc && curl -fsSL https://opencreativeruntime.com/skill.md -o ~/.claude/skills/orc/SKILL.md`
- An agent that loads skills from another directory: save it there as `orc/SKILL.md`.
- Any other agent: offer to add a line to the project's `AGENTS.md` that says to read
  https://opencreativeruntime.com/skill.md before working on the ORC project.

## 3. Start a project

Ask the user where to put the project. Suggest `~/orc/my-event`. Then unpack the template there:

```sh
mkdir -p ~/orc/my-event
curl -fsSL https://github.com/layerai/orc-starters/releases/latest/download/liveops-event-pack.tar.gz | tar -xz -C ~/orc/my-event
```

`liveops-event-pack` is a two-week in-game event: one mascot and one tagline, cut into 18 UA
videos and 6 store tiles across three ad targets, three locales and two openings. The templates
are in https://github.com/layerai/orc-starters; each release attaches one archive per template.

If the directory already holds files, ask before unpacking over them.

## 4. Build it once

The template sends every generation to the built-in `placeholder` generator and every test to
the `placeholder` judge, so this step needs no account and spends nothing.

```sh
cd ~/orc/my-event
orc init -y        # the local store in .orc/; a placeholder project has no plugins to approve
orc validate
orc plan           # what will be built, and why
orc build -y
orc report -o report.html
```

Open `report.html` for the user (`open` on macOS, `xdg-open` on Linux). It is one page that
needs no server: the project's graph, what the build made, lint, tests and previews of every
output.

If a command fails, read its message. orc says what is wrong and, usually, how to fix it. Fix it
and run the step again. Do not edit files under `.orc/`.

## 5. Tell the user where they are

Say, briefly:

- Where the project is, and that the report is open.
- That the outputs are placeholders. They show the project's shape, sizes and timing, not real
  art, and the test verdicts check nothing. Do not present them as real.
- What they can do next, and offer to do it:
  1. **Make it theirs.** Rename the project in `project.yaml`, then replace the yeti mascot
     (`entities/yeti.yaml` and its reference images), the tagline (`copy.yaml`) and the event
     dates (`feeds/winter.json`) with their own. After every edit, run `orc validate` and
     `orc plan`, and explain the plan.
  2. **Generate for real.** Help the user pick a generator plugin from
     https://github.com/layerai/orc#available-plugins. Its README says what to add under `plugins`
     in `project.yaml` and which credential it needs; route `"*"` to it under `routes.generate`.
     The user sets the credential themselves, as `ORC_CREDENTIAL_<NAME>` or in
     `~/.config/orc/credentials.yaml`. Never ask them to paste a secret into the chat. Then run
     `orc init` without `-y`, so the user approves the hosts and credentials the plugin asks for.
     Real builds can spend money: show `orc plan` and run `orc build` only when the user asks.
  3. **Ship it.** `orc publish` exports every deliverable that is built, lint-clean and passing
     its tests to `dist/`, for upload by hand, until a publisher plugin is routed.

## More

- ORC, this guide and the skill: https://github.com/layerai/orc
- Templates: https://github.com/layerai/orc-starters
- Target specs, the limits of each channel orc checks against: https://github.com/layerai/orc-targets
