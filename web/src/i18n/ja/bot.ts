export const bot: Record<string, string> = {
  // agent-fields
  Model: "モデル",
  Tools: "ツール",
  "agent_toolset_20260401. Unchecked tools are disabled. sibot has no approval UI, so checked tools run without asking. web_fetch / web_search need allowed hosts on the Environment tab.":
    "agent_toolset_20260401。チェックしていないツールは無効になります。sibot には承認 UI がないため、チェックしたツールは確認なしで実行されます。web_fetch / web_search を使うには「環境」タブで許可ホストを設定してください。",
  "System prompt": "システムプロンプト",

  // agent-tab
  "v{version} was made outside sibot": "v{version} は sibot の外で作成されました",
  Agent: "エージェント",
  "Saved as v{version}": "v{version} として保存しました",
  "New sessions use it.": "新しいセッションから使われます。",
  "New sessions stay on v{pinned} until you unpin.": "固定を解除するまで、新しいセッションは v{pinned} のままです。",
  "Change summary": "変更内容",
  "Saving creates v{version}. Running sessions keep the version they started on.":
    "保存すると v{version} が作成されます。実行中のセッションは開始時のバージョンのままです。",
  "e.g. Answer in shorter paragraphs": "例: 段落を短くして回答する",
  Discard: "変更を破棄",
  "Save as v{version}": "v{version} として保存",
  Versions: "バージョン",
  "New sessions use the latest version.": "新しいセッションは最新バージョンを使います。",
  "New sessions use v{pinned}, pinned. Unpin to follow the latest (v{latest}).":
    "新しいセッションは固定された v{pinned} を使います。固定を解除すると最新（v{latest}）に追従します。",
  "Following the latest version": "最新バージョンに追従します",
  "Use latest (v{version})": "最新を使う（v{version}）",
  Version: "バージョン",
  Change: "変更内容",
  "in use": "使用中",
  pinned: "固定",
  View: "表示",
  "Pinned to v{version}": "v{version} に固定しました",
  Pin: "固定",

  // environment-tab
  "Already in the list.": "すでにリストにあります。",
  "Enter a hostname.": "ホスト名を入力してください。",
  "Remove the scheme (https://).": "スキーム（https://）を外してください。",
  "Remove the path.": "パスを外してください。",
  "Remove the port.": "ポートを外してください。",
  "Use lowercase.": "小文字で入力してください。",
  'Wildcards are only allowed as a leading "*.".': "ワイルドカードは先頭の「*.」としてのみ使えます。",
  "Not a valid hostname.": "有効なホスト名ではありません。",
  "api.example.com or *.example.com": "api.example.com または *.example.com",
  Add: "追加",
  "No hosts: the sandbox can't reach the internet, and web_fetch / web_search return nothing.":
    "ホストがありません。サンドボックスはインターネットに接続できず、web_fetch / web_search は何も返しません。",
  "Remove {host}": "{host} を削除",
  Networking: "ネットワーク",
  "Only the hosts listed below. Recommended.": "下に挙げたホストのみ。推奨です。",
  "Any host on the internet.": "インターネット上のすべてのホスト。",
  "The agent can reach any host": "エージェントはどのホストにも接続できます",
  "Slack messages are untrusted input. With open networking, a crafted message could make the agent send thread contents anywhere.":
    "Slack のメッセージは信頼できない入力です。ネットワークを開放すると、細工されたメッセージによってエージェントがスレッドの内容を任意の宛先に送るおそれがあります。",
  "Bare hostnames only: no scheme, port or path. example.com matches exactly; *.example.com covers subdomains.":
    "ホスト名のみを指定します（スキーム・ポート・パスは不可）。example.com は完全一致、*.example.com はサブドメインに一致します。",
  "Adds a fixed list of registries (PyPI, npm, GitHub, apt, …) for the sandbox only, not for the web tools.":
    "決まったレジストリ（PyPI、npm、GitHub、apt など）を追加します。対象はサンドボックスのみで、Web ツールには適用されません。",
  "Lets the sandbox reach MCP servers configured on the agent.":
    "エージェントに設定された MCP サーバーへのサンドボックスからの接続を許可します。",
  "Review changes": "変更を確認",
  "Apply these networking changes?": "このネットワーク変更を適用しますか？",
  "Changing allowed_hosts will require the admin role.": "allowed_hosts の変更には admin ロールが必要になります。",
  Cancel: "キャンセル",
  "Environment updated": "環境を更新しました",
  Apply: "適用",

  // memory-tab
  "Memory is shared by everyone who talks to this bot": "メモリはこのボットと話すすべての人で共有されます",
  "The store belongs to the bot, not to a channel or a person. Anything the agent writes in one channel can be read back in every other allowed channel, by every allowed user.":
    "メモリストアはチャンネルや個人ではなくボットに属します。エージェントがあるチャンネルで書き込んだ内容は、許可された他のすべてのチャンネルで、許可されたすべてのユーザーが読み出せます。",
  Memory: "メモリ",
  "Memory on for new sessions": "新しいセッションでメモリをオンにしました",
  "Memory off for new sessions": "新しいセッションでメモリをオフにしました",
  "Attach the memory store to new sessions": "新しいセッションにメモリストアを接続する",
  Access: "アクセス",
  Instructions: "指示",
  "Tells the agent what to keep in memory and how to use it.": "何を記憶し、どう使うかをエージェントに指示します。",
  Save: "保存",
  Memories: "記憶",
  "Written by the agent during sessions. Read-only here.": "セッション中にエージェントが書き込みます。ここでは閲覧のみです。",
  "No memories yet": "記憶はまだありません",
  Path: "パス",
  Preview: "プレビュー",
  Updated: "更新",
  "Updated {date}": "{date} に更新",

  // repositories-tab
  "A Slack message can get the agent to push to these repositories":
    "Slack のメッセージでエージェントにこれらのリポジトリへプッシュさせることができます",
  "Everyone who talks to this bot can read these repositories":
    "このボットと話すすべての人がこれらのリポジトリを読めます",
  "Every session clones them, so anyone in an allowed channel can ask the agent what's inside.":
    "すべてのセッションがこれらをクローンするため、許可されたチャンネルの誰でもエージェントに中身を尋ねられます。",
  " With write permission, a message can also make the agent commit and push. Give write only to bots whose channels and users you fully trust.":
    "書き込み権限があると、メッセージでエージェントにコミットやプッシュもさせられます。書き込み権限は、チャンネルとユーザーを完全に信頼できるボットにだけ与えてください。",
  "Repositories saved": "リポジトリを保存しました",
  "New sessions clone them.": "新しいセッションからクローンされます。",
  Repositories: "リポジトリ",
  "GitHub repositories cloned into each new session before the agent starts. Optional. A bot uses one GitHub App, so it can only reach what that App is installed on. sibot issues a short-lived token from it for every session, limited to these repositories and permissions.":
    "エージェントの起動前に、新しいセッションごとにクローンされる GitHub リポジトリです（任意）。ボットは 1 つの GitHub App を使うため、その App がインストールされた範囲にしかアクセスできません。sibot はセッションごとに、この App から短期間有効なトークンを発行します。トークンはこれらのリポジトリと権限に限定されます。",
  "No GitHub App registered": "GitHub App が登録されていません",
  "Register it in Settings": "設定で登録",
  "An admin registers a GitHub App first; then repositories it is installed on can be bound here.":
    "まず admin が GitHub App を登録します。その後、App がインストールされたリポジトリをここで紐付けられます。",
  "GitHub App": "GitHub App",
  "Changing the App removes the repositories below: they belong to the current App.":
    "App を変更すると、下のリポジトリは削除されます。これらは現在の App に属しているためです。",
  "The bot can only bind repositories this App is installed on.":
    "ボットに紐付けられるのは、この App がインストールされたリポジトリだけです。",
  "Repositories removed": "リポジトリを削除しました",
  "Add them again from the new App.": "新しい App から追加し直してください。",
  "Choose a GitHub App": "GitHub App を選択",
  "No repositories: sessions start with an empty workspace.":
    "リポジトリがありません。セッションは空のワークスペースで始まります。",
  Repository: "リポジトリ",
  "Choose a repository": "リポジトリを選択",
  Permission: "権限",
  "Read (clone)": "読み取り（クローン）",
  "Read and write (push)": "読み書き（プッシュ）",
  "Remove repository": "リポジトリを削除",
  Checkout: "チェックアウト",
  "Default branch": "デフォルトブランチ",
  Branch: "ブランチ",
  Commit: "コミット",
  "Branch name": "ブランチ名",
  "Commit SHA": "コミット SHA",
  "Mount path": "マウント先",
  "Empty: {path}": "空欄の場合: {path}",
  "Add repository": "リポジトリを追加",
  "Only repositories the chosen App is installed on are listed.":
    "選択した App がインストールされたリポジトリだけが表示されます。",
  "GitHub App settings": "GitHub App の設定",
  "via {via}": "{via} 経由",
}
