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
  Channel: "チャンネル",
  "Remove #{name}": "#{name} を削除",
  "Remove @{name}": "@{name} を削除",
  "Where the bot answers mentions.": "ボットがメンションに応答する場所です。",
  "Only these channels": "指定したチャンネルだけ",
  "All channels the bot is in": "ボットが参加しているすべてのチャンネル",
  "With none listed, the bot answers no one.": "1 つも指定しないと、ボットは誰にも応答しません。",
  "Invite the bot to a channel in Slack to open it there.": "Slack でボットをチャンネルに招待すると、そのチャンネルで使えるようになります。",
  "The bot isn't in any channel yet.": "ボットはまだどのチャンネルにも参加していません。",
  "Now: {names}.": "現在: {names}。",
  "Search the bot's channels": "ボットのチャンネルを検索",
  "Private channels aren't offered: the Slack app lacks the groups:read scope.":
    "Slack アプリに groups:read スコープがないため、プライベートチャンネルは候補に出ません。",
  "No channel is listed, so mentions are ignored everywhere. Pick a channel to open the bot to it.":
    "チャンネルが 1 つも指定されていないため、どこでメンションされても無視されます。チャンネルを選ぶと、そのチャンネルでボットが使えるようになります。",
  "bot not in channel": "ボット未参加",
  "Slack sends the bot nothing from a channel it isn't in.": "参加していないチャンネルのメッセージは、Slack からボットに届きません。",
  "Whom the bot answers, in the channels above.": "上のチャンネルで、ボットが応答する相手です。",
  "Only these users": "指定したユーザーだけ",
  "All users": "すべてのユーザー",
  "Anyone who can post in the bot's channels.": "ボットのチャンネルに投稿できる人なら誰でも。",
  "Search the workspace's people": "ワークスペースのメンバーを検索",
  "No user is listed, so every mention is ignored. Pick users to let them talk to the bot.":
    "ユーザーが 1 人も指定されていないため、すべてのメンションが無視されます。ユーザーを選ぶと、その人がボットと会話できるようになります。",
  "Not among the workspace's active people": "ワークスペースの有効なメンバーにいません",
  "No matches": "一致するものがありません",
  "Reload from Slack": "Slack から読み込み直す",
  "Couldn't list from Slack": "Slack から一覧を取得できませんでした",
  "Couldn't list from Slack: {error}": "Slack から一覧を取得できませんでした: {error}",

  // slack
  "Create the Slack app": "Slack アプリを作成",
  "Show the manifest": "マニフェストを表示",
  "To paste it yourself: api.slack.com/apps → Create New App → From a manifest.":
    "自分で貼り付ける場合: api.slack.com/apps → Create New App → From a manifest",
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

  // github-app-card
  "Register GitHub App": "GitHub App を登録",
  "Register the GitHub App": "GitHub App の登録",
  "Replace App": "App を置き換え",
  "Replace {slug} with another App": "{slug} を別の App に置き換え",
  "sibot uses one App for all bots. Each bot gets tokens for only the repositories bound to it, so the App can be installed on every repository any bot may use.":
    "sibot はすべてのボットで 1 つの App を使います。各ボットには紐付けたリポジトリだけのトークンが発行されるため、App はいずれかのボットが使うすべてのリポジトリにインストールして構いません。",
  "Bots still bind repositories": "リポジトリを紐付けているボットがあります",
  "{bots}: their repositories are on the current App's installations. Remove them on the bots' Repositories tab first.":
    "{bots}: これらのリポジトリは現在の App のインストール先にあります。先に各ボットのリポジトリタブで削除してください。",
  "The GitHub App was removed": "GitHub App は削除されています",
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
  "Let bots clone GitHub repositories into their sessions, through one App for all bots. For each session sibot issues tokens that expire in an hour, each limited to one of that bot's repositories and its permission there, and refreshes them before each turn. GitHub enforces those limits, so bots stay apart even though they share the App.":
    "ボットがセッション内に GitHub リポジトリを clone できるようにします。App はすべてのボットで 1 つです。sibot はセッションごとに 1 時間で失効するトークンを発行し、それぞれをそのボットのリポジトリ 1 件とその権限に限定したうえで、ターンごとに更新します。この制限は GitHub が強制するため、App を共有していてもボット同士は分離されます。",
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
  "Global defaults. Each bot can override them on its Others tab.":
    "全体のデフォルト値です。各ボットのその他タブで上書きできます。",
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
  "Made outside sibot": "sibot の外で作成",
  "This bot's part. sibot adds its fixed part after it; see below.":
    "このボット固有の部分です。sibot が後ろに固定部分を付けます（下を参照）。",
  "sibot's fixed part (v{version}, {language}, read-only)": "sibot の固定部分（v{version}、{language}、読み取り専用）",
  "v{version} has sibot's fixed part in {language}, not in the bot's language":
    "v{version} の sibot の固定部分の言語（{language}）が、ボットの言語と異なります",
  "Prompt language": "プロンプトの言語",
  "The language of sibot's fixed part, and of the prompt a new bot starts with. It belongs to the bot: it doesn't follow the language of whoever edits it.":
    "sibot の固定部分と、新しいボットの最初のプロンプトの言語です。ボットごとの設定で、編集する人の言語には左右されません。",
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
