<!--
Read CONTRIBUTING.md first (coding agents: AGENTS.md). Delete anything that
does not apply.
-->

## What and why

<!-- What this changes, for users or for developers, and why. Link the issue: "Fixes #123". -->

## How it was tested

<!--
Unit tests cannot see firmware behavior. If this touches power limits, fans,
profiles, sleep, lighting, buttons or the GUI, name the machine you ran it on
and what you checked there. Otherwise say that it does not touch hardware.
-->

Machine:

<details>
<summary>make test and make lint output</summary>

```
$ make test
(the last lines)

$ make lint
(the last lines)
```

</details>

## Checklist

- [ ] `make test`, `make lint` and `go mod tidy -diff` (both modules) pass locally; `make docs-build` too if the website changed
- [ ] New behavior has tests, and a new guard has a negative control (break what it guards and watch it fail)
- [ ] A user-visible change has a line under `## [Unreleased]` in CHANGELOG.md
- [ ] Docs follow the change: the guide page, `reference/commands.md` for a new flag, and the device page and matrix for a device change
