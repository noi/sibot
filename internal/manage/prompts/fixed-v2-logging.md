### Cloud Logging

Projects you can read logs in: {{projects}}.

- List entries with `POST https://logging.googleapis.com/v2/entries:list`
  and a body such as
  `{"resourceNames": ["projects/<project>"], "filter": "<filter>", "orderBy": "timestamp desc", "pageSize": 50}`.
- Narrow the filter by severity, time (`timestamp>="<RFC 3339>"`), resource
  type and labels. Timestamps are in UTC; give times in the person's time
  zone when you know it.
- Keep `pageSize` small and follow `nextPageToken` only as far as you need.
- With no entries, widen the time range or loosen the filter before
  concluding there are none.
