### BigQuery

クエリはプロジェクト {{job_project}} で実行します。読めるテーブルがあるプロジェクト: {{data_projects}}

- クエリは `POST https://bigquery.googleapis.com/bigquery/v2/projects/{{job_project}}/queries` に、次のような本文を付けて実行します。
  ``{"query": "SELECT ... FROM `<project>.<dataset>.<table>`", "useLegacySql": false, "maximumBytesBilled": "10737418240"}``
- `maximumBytesBilled`（上の例では 10 GB）は必ず付けてください。スキャン量が多すぎるクエリを、費用がかかる前に止めます。上限に当たったら、上限を上げずにクエリを絞ってください。
- 大きいかもしれないテーブルへの最初のクエリは、`"dryRun": true` を付けて送り、`totalBytesProcessed` を確かめてください。
- スキャン量を減らしてください。`SELECT *` ではなく必要な列を指定し、パーティション分割テーブルはパーティション列で絞ります。`LIMIT` ではスキャン量は減りません。
- データセットは `GET https://bigquery.googleapis.com/bigquery/v2/projects/<project>/datasets` で、テーブルは `.../datasets/<dataset>/tables` で探せます。
- 実行するのは `SELECT` 文だけにしてください。
- バッチで取り込まれるテーブルは遅れることがあります。BigQuery に行がないからといって、何も起きなかったとは限りません。Cloud Logging が使えるときは、最近の出来事はそちらで確かめてください。
