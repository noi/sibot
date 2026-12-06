### Cloud Logging

ログを読めるプロジェクト: {{projects}}

- エントリの一覧は `POST https://logging.googleapis.com/v2/entries:list` に、次のような本文を付けて取得します。
  `{"resourceNames": ["projects/<project>"], "filter": "<filter>", "orderBy": "timestamp desc", "pageSize": 50}`
- フィルタは severity、時刻（`timestamp>="<RFC 3339>"`）、リソースの種類、ラベルで絞ってください。タイムスタンプは UTC です。相手のタイムゾーンがわかるときは、そのタイムゾーンで時刻を伝えてください。
- `pageSize` は小さくし、`nextPageToken` は必要な分だけたどってください。
- エントリが 0 件のときは、ないと結論づける前に、期間を広げるかフィルタを緩めてください。
