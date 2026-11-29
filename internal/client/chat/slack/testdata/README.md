# Test fixtures

These Socket Mode envelopes are **hand-written**, not captured from a real
workspace. They follow the envelope example in Slack's "Using Socket Mode"
guide and the event payload examples on the `app_mention`, `message`,
`message_changed`, `message_deleted` and `thread_broadcast` reference pages.
The `message_*` ones are events the adapter must drop: the bot no longer
subscribes to `message.channels`, but an app set up before that still
receives them, and only `app_mention` reaches the bot.
IDs, timestamps and the token are made up; `U0SIBOT` / `B0SIBOT` is the bot.

`app_mention_root_retry.json` is a redelivery of `app_mention_root.json`:
same `event_id`, a new `envelope_id`, and `retry_attempt`/`retry_reason` set.
`app_mention_with_link.json` has a message link (permalink) as Slack writes
it in the text: wrapped in `<url|label>`, with `&` escaped as `&amp;`.

Replace them with captured envelopes once the adapter has run against a
sandbox workspace.
