import { ctx } from "../index"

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
  [ctx("memory access", "Access")]: "権限",
  Instructions: "指示",
  "Tells the agent what to keep in memory and how to use it.": "何を記憶し、どう使うかをエージェントに指示します。",
  Save: "保存",
  Memories: "記憶",
  "No memories yet": "記憶はまだありません",
  Path: "パス",
  Preview: "プレビュー",
  Updated: "更新",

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
  "GitHub repositories cloned into each new session before the agent starts. Optional. sibot issues a short-lived token from its GitHub App for every session, limited to these repositories and permissions, so the bot reaches only what is listed here.":
    "エージェントの起動前に、新しいセッションごとにクローンされる GitHub リポジトリです（任意）。sibot はセッションごとに GitHub App から短期間有効なトークンを発行し、これらのリポジトリと権限に限定します。そのためボットがアクセスできるのはここに挙げたものだけです。",
  "No GitHub App registered": "GitHub App が登録されていません",
  "Register it in Settings": "設定で登録",
  "An admin registers a GitHub App first; then repositories it is installed on can be bound here.":
    "まず admin が GitHub App を登録します。その後、App がインストールされたリポジトリをここで紐付けられます。",
  "Couldn't read the App's installations": "App のインストール先を読み込めませんでした",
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
  "Only repositories the GitHub App is installed on are listed.":
    "GitHub App がインストールされたリポジトリだけが表示されます。",
  "GitHub App settings": "GitHub App の設定",

  // gcp-tab
  "Google Cloud": "Google Cloud",
  "Couldn't load the Google Cloud settings": "Google Cloud の設定を読み込めませんでした",
  Retry: "再試行",
  Saved: "保存しました",
  "Saved. Stopped {n} running turns, which said so in their threads.":
    "保存しました。実行中のターンを {n} 件止め、それぞれのスレッドでそう伝えました。",
  "Service account": "サービスアカウント",
  "sibot impersonates it. Grant it read roles only, with the commands below.":
    "sibot がこのアカウントになりすまします。下のコマンドで、読み取りのロールだけを付与してください。",
  "Want name@project.iam.gserviceaccount.com.": "name@project.iam.gserviceaccount.com の形で入力してください。",
  "Required to turn a service on.": "サービスをオンにするには必要です。",
  "Not a project ID: {value}.": "プロジェクト ID ではありません: {value}",
  "One project only.": "プロジェクトは 1 つだけです。",
  "A project is listed twice.": "同じプロジェクトが 2 回あります。",
  "Required while the service is on.": "サービスがオンの間は必要です。",
  "Other bots use this service account": "ほかのボットもこのサービスアカウントを使っています",
  "They see the same data as this bot:": "これらのボットは、このボットと同じデータを見られます:",
  "On. Turning it off takes effect from each thread's next turn, and stops the turns running now.":
    "オンです。オフにすると、各スレッドの次のターンから反映され、実行中のターンは止まります。",
  "Off. Turning it on applies to new threads only.": "オフです。オンにすると、新しいスレッドにだけ反映されます。",
  "Applies to new threads only: threads already going keep what they started with.":
    "新しいスレッドにだけ反映されます。進行中のスレッドは、開始時の設定のままです。",
  "Takes effect from each thread's next turn. Turns running now are stopped, and say so in their thread.":
    "各スレッドの次のターンから反映されます。実行中のターンは止まり、そのスレッドでそう伝えます。",
  "Projects to read logs in": "ログを読むプロジェクト",
  "Job project, where queries run": "ジョブプロジェクト（クエリを実行する）",
  "Data projects, whose tables it reads": "データプロジェクト（テーブルを読む）",
  "Project IDs, separated by commas.": "プロジェクト ID をカンマ区切りで入力します。",
  "A project ID.": "プロジェクト ID を 1 つ入力します。",
  "Needs {role}.": "{role} が必要です。",
  "The agent is told to set maximumBytesBilled (10 GB) on every query. The real cap is a per-user daily query quota on the job project; see the README.":
    "エージェントには、すべてのクエリに maximumBytesBilled（10 GB）を付けるよう指示しています。本当の上限は、ジョブプロジェクトに設定するユーザーごとの 1 日あたりのクエリ割り当てです。README を参照してください。",
  "Permission check": "権限のチェック",
  "The bot service checks the service account when the settings change, when it starts, and when you ask: what the enabled services need, and what the disabled ones would no longer need.":
    "設定の変更時、起動時、依頼したときに、ボットサービスがサービスアカウントをチェックします。オンのサービスに必要な権限と、オフのサービスにはもう要らない権限を確かめます。",
  "Waiting for the bot service to check…": "ボットサービスのチェックを待っています…",
  "Checked {ago}": "{ago}にチェック",
  "Not checked yet": "まだチェックしていません",
  "Check again": "再チェック",
  "The last turn ran without a token": "直近のターンはトークンなしで実行されました",
  "Couldn't check the service account": "サービスアカウントをチェックできませんでした",
  "The service account holds what the enabled services need, and nothing the disabled ones would.":
    "サービスアカウントは、オンのサービスに必要な権限を持ち、オフのサービスの権限は持っていません。",
  Service: "サービス",
  Project: "プロジェクト",
  Found: "結果",
  "Missing:": "不足:",
  "Still held while the service is off:": "サービスがオフなのに残っている権限:",
  "IAM setup": "IAM の設定",
  "sibot never changes IAM. Run these yourself, as someone who can create service accounts and grant roles: create the account, grant it read roles on the enabled services' projects, and let the bot service mint its tokens (on this account only, not the whole project).":
    "sibot が IAM を変更することはありません。サービスアカウントの作成とロールの付与ができるアカウントで、次のコマンドを自分で実行してください。アカウントを作り、オンのサービスのプロジェクトで読み取りのロールを付与し、ボットサービスがトークンを発行できるようにします（このアカウントに対してだけで、プロジェクト全体ではありません）。",
  "Running locally: replace YOUR_EMAIL with the account of the Application Default Credentials that run sibot. On Cloud Run the command names the bot service's account.":
    "ローカルで動かすときは、YOUR_EMAIL を sibot を動かす Application Default Credentials のアカウントに置き換えてください。Cloud Run では、コマンドにボットサービスのアカウントが入ります。",
  "Copy all": "すべてコピー",
  "Revoke what the disabled services no longer need": "オフのサービスにもう要らない権限を取り消す",
}
