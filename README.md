# Workmux Status

Report PiG activity and approval prompts to Workmux in tmux.

**What it changes:** It connects PiG to Workmux in tmux so you can see when a session is working, waiting, or done. It also updates the pane title in interactive sessions and can track Safe Guard confirmations and subagent activity. It complements Workmux rather than replacing it. Prompt text is passed to the local Workmux process for status notifications.

## Install

Requires PiG, Go 1.26 or newer, and `workmux` on `PATH`. If you already load a local copy of `workmux-status`, remove that entry before installing this package to avoid duplicate registrations.

```sh
pig install git:https://github.com/1mpossible-code/pig-workmux-status.git
```

Restart PiG in a Workmux-managed tmux pane, then start a turn to see the status update. To uninstall the bridge, use `pig remove` with the same Git URL; Workmux itself is unaffected.

## Check a checkout

```sh
(cd extensions/workmux-status && GOWORK=off go test -mod=readonly ./...)
pig install --validate-only .
```
