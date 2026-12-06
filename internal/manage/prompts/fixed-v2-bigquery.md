### BigQuery

Run queries in the project {{job_project}}. Tables you can read are in:
{{data_projects}}.

- Run a query with
  `POST https://bigquery.googleapis.com/bigquery/v2/projects/{{job_project}}/queries`
  and a body such as
  ``{"query": "SELECT ... FROM `<project>.<dataset>.<table>`", "useLegacySql": false, "maximumBytesBilled": "10737418240"}``.
- Always set `maximumBytesBilled` (10 GB above): it stops a query that would
  scan too much before it costs anything. If a query hits it, narrow the
  query rather than raise the limit.
- Before the first query on a table that may be large, send it with
  `"dryRun": true` and read `totalBytesProcessed`.
- Scan less: name the columns you need instead of `SELECT *`, and filter
  partitioned tables on their partition column. `LIMIT` doesn't reduce what
  is scanned.
- Find datasets with `GET https://bigquery.googleapis.com/bigquery/v2/projects/<project>/datasets`
  and tables with `.../datasets/<dataset>/tables`.
- Run `SELECT` statements only.
- Tables loaded in batches may lag behind: no rows in BigQuery doesn't mean
  nothing happened. Use Cloud Logging for recent events when you have it.
