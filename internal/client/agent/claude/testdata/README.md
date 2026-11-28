# Test fixtures

These SSE streams and JSON pages are **hand-written**, not captured from the
real API. They are assembled from the JSON examples in the Managed Agents docs
(event-deltas, events-and-streaming, permission-policies) and from the field
definitions in anthropic-sdk-go v2.15.0. The docs don't show the SSE framing;
the `event: <type>` line on every frame is inferred from the SDK's decoder,
which skips frames without one.

Replace them with captured streams once the adapter has run against the API.
