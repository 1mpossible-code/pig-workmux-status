# Workmux Status

Report PiG activity and approval prompts to Workmux in tmux.

Requires `workmux` on `PATH`. Reports working, waiting, and done status; optionally tracks Safe Guard confirmations and subagent activity. Updates the tmux pane title when running interactively. Prompt text is sent to the local Workmux process for status notifications.

## Install

Requires PiG and Go 1.26 or newer. If you already load a local copy of `workmux-status`, remove that entry before installing this package to avoid duplicate registrations.

```sh
pig install git:https://github.com/1mpossible-code/pig-workmux-status.git
```

## Check a checkout

```sh
(cd extensions/workmux-status && GOWORK=off go test -mod=readonly ./...)
pig install --validate-only .
```
