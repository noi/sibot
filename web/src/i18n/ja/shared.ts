export const shared: Record<string, string> = {
  // common
  running: "稼働中",
  stopped: "停止中",
  error: "エラー",
  Copy: "コピー",
  "Copy ID": "ID をコピー",
  "Copied to clipboard": "クリップボードにコピーしました",
  "admin only": "admin のみ",
  "Will require the admin role once login lands": "ログイン機能の導入後は admin ロールが必要になります",

  // data-table
  "Nothing here yet.": "まだ何もありません。",

  // allow-lists
  Add: "追加",
  "This bot answers no one": "このボットは誰にも応答しません",
  "No channel is allowed yet, so mentions are ignored everywhere. Add a channel to open the bot to it.":
    "許可チャンネルがまだないため、どこでメンションされても無視されます。チャンネルを追加すると、そのチャンネルでボットが使えるようになります。",
  Channel: "チャンネル",
  Mode: "モード",
  "Only thread mode exists for now": "現在はスレッドモードのみです",
  "thread (1 thread = 1 session)": "thread（1 スレッド = 1 セッション）",
  "Remove #{name}": "#{name} を削除",
  "Remove @{name}": "@{name} を削除",
  "Everyone in the allowed channels": "許可チャンネルの全員",
  "With no users listed, anyone who can post in an allowed channel can talk to the bot. Add users to limit it to them.":
    "許可ユーザーが未登録の場合、許可チャンネルに投稿できる人なら誰でもボットと会話できます。ユーザーを追加すると、そのユーザーだけに制限されます。",

  // slack
  "Copy manifest": "マニフェストをコピー",
  "Save tokens": "トークンを保存",
  Set: "設定済み",
  "Not set": "未設定",
  "Bot token": "Bot トークン",
  "App-level token": "App-level トークン",
  "Bot User OAuth Token (xoxb-…). Leave empty to keep the current one.":
    "Bot User OAuth Token（xoxb-…）。空欄のままにすると現在のトークンを維持します。",
  "Socket Mode token with connections:write (xapp-…). Leave empty to keep the current one.":
    "connections:write を持つ Socket Mode 用トークン（xapp-…）。空欄のままにすると現在のトークンを維持します。",
  "•••••••• (stored, never shown again)": "••••••••（保存済み・再表示されません）",
  "Tokens are encrypted in sibot's database and can only be replaced, not read back.":
    "トークンは sibot のデータベースに暗号化して保存され、置き換えはできますが読み出すことはできません。",
  "What Slack reports for the stored bot token.": "保存されている Bot トークンについて Slack が返す情報です。",
  Workspace: "ワークスペース",
  "Bot user": "ボットユーザー",
  "No token stored yet.": "トークンはまだ保存されていません。",
  "Run auth.test again": "auth.test を再実行",

  // threads-table
  "Thread actions": "スレッドの操作",
  "Open in Slack": "Slack で開く",
  "Open session in Console": "Console でセッションを開く",
  "Archive session": "セッションをアーカイブ",
  "Archive this session?": "このセッションをアーカイブしますか？",
  Cancel: "キャンセル",
  "Session archived": "セッションをアーカイブしました",
  Archive: "アーカイブ",
  Thread: "スレッド",
  "{n} turn": "{n} ターン",
  "{n} turns": "{n} ターン",
  Status: "状態",
  active: "進行中",
  archived: "アーカイブ済み",
  "Last activity": "最終アクティビティ",
  "No threads match.": "該当するスレッドはありません。",

  // github-apps-card
  "Register GitHub App": "GitHub App を登録",
  "Register a GitHub App": "GitHub App の登録",
  "One App per group of bots that may see the same repositories. A bot can only reach what its App is installed on.":
    "同じリポジトリを参照してよいボットのグループごとに App を 1 つ用意します。ボットがアクセスできるのは、その App がインストールされているリポジトリだけです。",
  "Private key": "秘密鍵",
  "Encrypted in sibot's database and never shown again. It can mint tokens for every repository this App is installed on.":
    "sibot のデータベースに暗号化して保存され、再表示されません。この App がインストールされたすべてのリポジトリのトークンを発行できます。",
  "Register and check": "登録して確認",
  "Replace key": "鍵を置き換え",
  "Private key replaced": "秘密鍵を置き換えました",
  "Delete the old key on GitHub.": "GitHub で古い鍵を削除してください。",
  "Replace the private key of {slug}": "{slug} の秘密鍵を置き換え",
  "Generate a new key on GitHub, paste it here, then delete the old key there. Running sessions keep their current tokens until the next refresh.":
    "GitHub で新しい鍵を生成してここに貼り付け、その後 GitHub で古い鍵を削除してください。実行中のセッションは次の更新まで現在のトークンを使い続けます。",
  "New private key": "新しい秘密鍵",
  Replace: "置き換え",
  Remove: "削除",
  "{slug} is still in use": "{slug} はまだ使用中です",
  "Remove {slug}?": "{slug} を削除しますか？",
  "{bots} binds repositories through it. Remove them on the bots' Repositories tab first.":
    "{bots} がこの App 経由でリポジトリを紐付けています。先にボットのリポジトリタブで削除してください。",
  "{bots} bind repositories through it. Remove them on the bots' Repositories tab first.":
    "{bots} がこの App 経由でリポジトリを紐付けています。先に各ボットのリポジトリタブで削除してください。",
  "sibot forgets the App and deletes its private key. Uninstall the App on GitHub as well.":
    "sibot は App の登録を解除し、秘密鍵を削除します。GitHub でも App をアンインストールしてください。",
  Close: "閉じる",
  "{slug} removed": "{slug} を削除しました",
  "key set": "鍵設定済み",
  "key set {date}": "鍵設定済み {date}",
  "Used by": "使用ボット:",
  "no bot": "なし",
  "installation {id}": "インストール {id}",
  "contents: read and write": "contents: 読み書き",
  "contents: read": "contents: 読み取り",
  unused: "未使用",
  "{n} installation": "インストール {n} 件",
  "{n} installations": "インストール {n} 件",
  "{n} repository": "リポジトリ {n} 件",
  "{n} repositories": "リポジトリ {n} 件",
  Check: "確認",
  "Installations on GitHub": "GitHub のインストール",
  "Let bots clone GitHub repositories into their sessions. Each bot uses at most one App, so register one App per group of bots that may see the same repositories: GitHub then limits each bot to what its App is installed on. For each session sibot issues a token that expires in an hour, limited to that bot's repositories and permissions, and refreshes it before each turn.":
    "ボットがセッション内に GitHub リポジトリを clone できるようにします。各ボットが使える App は最大 1 つなので、同じリポジトリを参照してよいボットのグループごとに App を登録します。これにより GitHub が各ボットのアクセスを、その App のインストール先に制限します。sibot はセッションごとに 1 時間で失効するトークンを発行し、そのボットのリポジトリと権限に限定したうえで、ターンごとに更新します。",
  "No GitHub App yet: bots can't bind repositories.":
    "GitHub App がまだありません。ボットはリポジトリを紐付けられません。",

  // threads page
  Threads: "スレッド",
  "One Slack thread is one Managed Agents session. Archiving a session makes the next mention in that thread start a new one.":
    "Slack の 1 スレッドが Managed Agents の 1 セッションに対応します。セッションをアーカイブすると、そのスレッドで次にメンションしたときに新しいセッションが始まります。",
  "All bots": "すべてのボット",
  All: "すべて",
  Active: "進行中",
  Archived: "アーカイブ済み",
  "{n} thread": "{n} スレッド",
  "{n} threads": "{n} スレッド",

  // settings page
  Settings: "設定",
  "Global defaults. Each bot can override them on its Settings tab.":
    "全体のデフォルト値です。各ボットの設定タブで上書きできます。",
  Defaults: "デフォルト",
  "Defaults saved": "デフォルトを保存しました",
  "Overridden by {bots}. Minimum 1m.": "{bots} で上書きされています。最小 1m。",
  "Minimum 1m.": "最小 1m。",
  "Default model for new bots": "新しいボットのデフォルトモデル",
  "Save defaults": "デフォルトを保存",

  // admin API
  starting: "起動中",
  "Loading…": "読み込み中…",
  "Can't reach sibot: {error}": "sibot に接続できません: {error}",
  "No login yet · loopback only": "ログインなし · ループバックのみ",
  "Couldn't read from the API": "API から読み込めませんでした",
  "Couldn't read this from the API": "API から読み込めませんでした",
  "Setup unfinished": "作成が完了していません",
  "This bot's setup is unfinished": "このボットの作成は完了していません",
  "Finish setup": "作成を完了する",
  "Setup finished": "作成を完了しました",
  "not made yet": "まだ作成されていません",
  "No Slack app yet": "Slack アプリ未設定",
  "Save the Slack tokens first": "先に Slack のトークンを保存してください",
  "Slack accepts both tokens": "Slack は両方のトークンを受け付けました",
  "Slack rejected the tokens": "Slack がトークンを受け付けませんでした",
  "Tokens ok": "トークンを確認しました",
  App: "アプリ",
  "Channel ID": "チャンネル ID",
  "User ID": "ユーザー ID",
  "name (optional)": "名前（任意）",
  "A channel ID starts with C (or G) and has only uppercase letters and digits.":
    "チャンネル ID は C（または G）で始まり、英大文字と数字だけでできています。",
  "A user ID starts with U (or W) and has only uppercase letters and digits.":
    "ユーザー ID は U（または W）で始まり、英大文字と数字だけでできています。",
  "Made outside sibot": "sibot の外で作成",
  "This bot's part. sibot adds its fixed part after it; see below.":
    "このボット固有の部分です。sibot が後ろに固定部分を付けます（下を参照）。",
  "sibot's fixed part (v{version}, read-only)": "sibot の固定部分（v{version}、読み取り専用）",
  "sibot's fixed part is newer than v{version}'s": "sibot の固定部分が v{version} のものより新しくなっています",
  "Saving makes a new version with the current fixed part. Until then, new sessions keep the old one.":
    "保存すると、今の固定部分で新しいバージョンが作られます。それまでは新しいセッションも古い固定部分のままです。",
  Size: "サイズ",
  "{n} bytes": "{n} バイト",
  "Written by the agent during sessions. Read-only here; open the store in the Console to read them.":
    "セッション中にエージェントが書き込みます。ここでは一覧のみで、中身は Console のメモリストアで読めます。",
  "{slug}: {n} installation": "{slug}: インストール {n} 件",
  "{slug}: {n} installations": "{slug}: インストール {n} 件",
  "{slug}: {installations}, {repositories}": "{slug}: {installations}、{repositories}",
}
