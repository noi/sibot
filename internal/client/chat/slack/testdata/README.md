# Test fixtures

These Socket Mode envelopes are **hand-written**, not captured from a real
workspace. They follow the envelope example in Slack's "Using Socket Mode"
guide and the event payload examples on the `app_mention`, `message`,
`message_changed`, `message_deleted` and `thread_broadcast` reference pages.
The `message_*` ones are events the adapter must drop: an app subscribed
to `message.channels` receives them, but only `app_mention` reaches the bot.
IDs, timestamps and the token are made up; `U0SIBOT` / `B0SIBOT` is the bot.

`app_mention_root_retry.json` is a redelivery of `app_mention_root.json`:
same `event_id`, a new `envelope_id`, and `retry_attempt`/`retry_reason` set.

Replace them with captured envelopes once the adapter has run against a
sandbox workspace.
