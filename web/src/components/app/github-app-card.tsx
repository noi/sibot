import { schemaResolver } from "@/lib/form"
import { ArrowLeftRightIcon, ExternalLinkIcon, KeyRoundIcon, PlusIcon, RefreshCwIcon, Trash2Icon, TriangleAlertIcon } from "lucide-react"
import { useState } from "react"
import { useForm } from "react-hook-form"
import { Link } from "react-router"
import { toast } from "sonner"
import { z } from "zod"

import { AdminOnly, Field, Mono } from "@/components/app/common"
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogTrigger,
} from "@/components/ui/alert-dialog"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle, DialogTrigger } from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Textarea } from "@/components/ui/textarea"
import { useI18n } from "@/i18n"
import { formatDate } from "@/lib/sibot"
import { actions, botsWithRepositories, perform, useDB } from "@/api/store"
import type { GitHubApp } from "@/api/types"

const PEM_RE = /^-----BEGIN (RSA )?PRIVATE KEY-----[\s\S]+-----END (RSA )?PRIVATE KEY-----\s*$/

const pem = z
  .string()
  .trim()
  .regex(PEM_RE, "Paste the whole .pem file GitHub downloaded, including the BEGIN/END lines.")

// RegisterDialog registers the App, or replaces current with another one.
// Replacing waits until no bot has repositories: theirs are on the current
// App's installations.
function RegisterDialog({ current, blockedBy }: { current: GitHubApp | null; blockedBy: string[] }) {
  const [open, setOpen] = useState(false)
  const { lang, t } = useI18n()
  const schema = z.object({
    appId: z
      .string()
      .trim()
      .regex(/^\d+$/, "The App ID is a number (the App's General page → About).")
      .refine((v) => Number(v) !== current?.appId, "This is the current App: replace its key instead."),
    privateKey: pem,
  })
  const form = useForm<z.infer<typeof schema>>({ resolver: schemaResolver(schema), defaultValues: { appId: "", privateKey: "" } })
  const e = form.formState.errors
  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        setOpen(o)
        if (!o) form.reset()
      }}
    >
      <DialogTrigger asChild>
        {current ? (
          <Button variant="outline" size="sm">
            <ArrowLeftRightIcon /> {t("Replace App")}
          </Button>
        ) : (
          <Button size="sm">
            <PlusIcon /> {t("Register GitHub App")}
          </Button>
        )}
      </DialogTrigger>
      <DialogContent className="sm:max-w-xl">
        <form
          className="flex flex-col gap-4"
          onSubmit={form.handleSubmit(async (v) => {
            const app = await perform(
              () => actions.saveGitHubApp(Number(v.appId), v.privateKey),
              (a) => t(a.installations.length === 1 ? "{slug}: {n} installation" : "{slug}: {n} installations", { slug: a.slug, n: a.installations.length }),
            )
            if (app) setOpen(false)
          })}
        >
          <DialogHeader>
            <DialogTitle>{current ? t("Replace {slug} with another App", { slug: current.slug }) : t("Register the GitHub App")}</DialogTitle>
            <DialogDescription>
              {t(
                "sibot uses one App for all bots. Each bot gets tokens for only the repositories bound to it, so the App can be installed on every repository any bot may use.",
              )}
            </DialogDescription>
          </DialogHeader>
          {blockedBy.length > 0 && (
            <Alert variant="destructive">
              <TriangleAlertIcon />
              <AlertTitle>{t("Bots still bind repositories")}</AlertTitle>
              <AlertDescription>
                {t(
                  "{bots}: their repositories are on the current App's installations. Remove them on the bots' Repositories tab first.",
                  { bots: blockedBy.join(", ") },
                )}
              </AlertDescription>
            </Alert>
          )}
          <ol className="text-muted-foreground list-decimal space-y-1 pl-5 text-xs">
            {lang === "ja" ? (
              <>
                <li>
                  GitHub で GitHub App を作成します（organization settings → Developer settings → GitHub Apps）。Webhook
                  や callback URL は不要です。
                </li>
                <li>
                  Repository permissions は <Mono>Contents: Read-only</Mono> と <Mono>Metadata: Read-only</Mono>{" "}
                  にします。push が必要なボットがある場合のみ <Mono>Contents: Read and write</Mono> を選びます。
                </li>
                <li>
                  いずれかのボットが使うリポジトリにインストールします（「Only select repositories」）。各ボットが触れるのは、ボットごとに紐付けたリポジトリだけです。
                </li>
                <li>秘密鍵を生成し、ダウンロードした .pem ファイルをここに貼り付けます。</li>
              </>
            ) : (
              <>
                <li>
                  On GitHub, create a GitHub App (organization settings → Developer settings → GitHub Apps). No webhook
                  or callback URL is needed.
                </li>
                <li>
                  Repository permissions: <Mono>Contents: Read-only</Mono> and <Mono>Metadata: Read-only</Mono>. Choose{" "}
                  <Mono>Contents: Read and write</Mono> only if some bot must push.
                </li>
                <li>
                  Install it on the repositories any bot may use (“Only select repositories”). Each bot reaches only the
                  ones bound to it.
                </li>
                <li>Generate a private key and paste the downloaded .pem file here.</li>
              </>
            )}
          </ol>
          <Field htmlFor="gh-app-id" label="App ID" error={e.appId?.message}>
            <Input id="gh-app-id" inputMode="numeric" className="w-40 font-mono" placeholder="1043217" {...form.register("appId")} />
          </Field>
          <Field
            htmlFor="gh-key"
            label={t("Private key")}
            error={e.privateKey?.message}
            hint={t(
              "Encrypted in sibot's database and never shown again. It can mint tokens for every repository this App is installed on.",
            )}
          >
            <Textarea
              id="gh-key"
              rows={5}
              className="font-mono text-xs"
              placeholder={"-----BEGIN RSA PRIVATE KEY-----\n…\n-----END RSA PRIVATE KEY-----"}
              {...form.register("privateKey")}
            />
          </Field>
          <div className="flex justify-end">
            <Button type="submit" disabled={blockedBy.length > 0}>
              {t("Register and check")}
            </Button>
          </div>
        </form>
      </DialogContent>
    </Dialog>
  )
}

function ReplaceKeyDialog({ app }: { app: GitHubApp }) {
  const [open, setOpen] = useState(false)
  const { t } = useI18n()
  const form = useForm<{ privateKey: string }>({
    resolver: schemaResolver(z.object({ privateKey: pem })),
    defaultValues: { privateKey: "" },
  })
  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        setOpen(o)
        if (!o) form.reset()
      }}
    >
      <DialogTrigger asChild>
        <Button variant="outline" size="sm">
          <KeyRoundIcon /> {t("Replace key")}
        </Button>
      </DialogTrigger>
      <DialogContent>
        <form
          className="flex flex-col gap-4"
          onSubmit={form.handleSubmit(async (v) => {
            const done = await perform(() => actions.replaceGitHubAppKey(v.privateKey))
            if (!done) return
            toast.success(t("Private key replaced"), { description: t("Delete the old key on GitHub.") })
            setOpen(false)
          })}
        >
          <DialogHeader>
            <DialogTitle>{t("Replace the private key of {slug}", { slug: app.slug })}</DialogTitle>
            <DialogDescription>
              {t(
                "Generate a new key on GitHub, paste it here, then delete the old key there. Running sessions keep their current tokens until the next refresh.",
              )}
            </DialogDescription>
          </DialogHeader>
          <Field htmlFor="gh-new-key" label={t("New private key")} error={form.formState.errors.privateKey?.message}>
            <Textarea id="gh-new-key" rows={5} className="font-mono text-xs" {...form.register("privateKey")} />
          </Field>
          <div className="flex justify-end">
            <Button type="submit">{t("Replace")}</Button>
          </div>
        </form>
      </DialogContent>
    </Dialog>
  )
}

function RemoveAppButton({ app, usedBy }: { app: GitHubApp; usedBy: string[] }) {
  const { t } = useI18n()
  return (
    <AlertDialog>
      <AlertDialogTrigger asChild>
        <Button variant="outline" size="sm" className="text-destructive">
          <Trash2Icon /> {t("Remove")}
        </Button>
      </AlertDialogTrigger>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{usedBy.length
              ? t("{slug} is still in use", { slug: app.slug })
              : t("Remove {slug}?", { slug: app.slug })}</AlertDialogTitle>
          <AlertDialogDescription>
            {usedBy.length
              ? t(
                  usedBy.length === 1
                    ? "{bots} binds repositories through it. Remove them on the bots' Repositories tab first."
                    : "{bots} bind repositories through it. Remove them on the bots' Repositories tab first.",
                  { bots: usedBy.join(", ") },
                )
              : t("sibot forgets the App and deletes its private key. Uninstall the App on GitHub as well.")}
          </AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel>{usedBy.length ? t("Close") : t("Cancel")}</AlertDialogCancel>
          {!usedBy.length && (
            <AlertDialogAction
              variant="destructive"
              onClick={() => void perform(() => actions.removeGitHubApp(), t("{slug} removed", { slug: app.slug }))}
            >
              {t("Remove")}
            </AlertDialogAction>
          )}
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}

function AppBlock({ app }: { app: GitHubApp }) {
  const db = useDB()
  const { t } = useI18n()
  const bots = botsWithRepositories(db)
  const usage = (fullName: string) =>
    bots.filter((b) => b.repositories.some((r) => r.fullName === fullName))
  return (
    <div className="flex flex-col gap-3 rounded-lg border p-4">
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div className="min-w-0">
          <a
            href={`https://github.com/apps/${app.slug}`}
            target="_blank"
            rel="noreferrer"
            className="inline-flex items-center gap-1 font-medium hover:underline"
          >
            {app.slug} <ExternalLinkIcon className="size-3" />
          </a>
          <div className="text-muted-foreground flex flex-wrap items-center gap-x-2 text-xs">
            <span>
              App ID <Mono>{app.appId}</Mono>
            </span>
            <span className="inline-flex items-center gap-1">
              <KeyRoundIcon className="size-3" />{" "}
              {app.keyUpdatedAt ? t("key set {date}", { date: formatDate(app.keyUpdatedAt) }) : t("key set")}
            </span>
          </div>
          {app.error && <div className="text-destructive text-xs">{app.error}</div>}
        </div>
        <div className="text-muted-foreground text-xs">
          {t("Used by")}{" "}
          {bots.length
            ? bots.map((b, i) => (
                <span key={b.id}>
                  {i > 0 && ", "}
                  <Link to={`/bots/${b.id}?tab=repositories`} className="text-foreground hover:underline">
                    {b.name}
                  </Link>
                </span>
              ))
            : t("no bot")}
        </div>
      </div>
      {app.installations.map((inst) => (
        <div key={inst.id} className="bg-muted/40 flex flex-col gap-2 rounded-md p-3">
          <div className="flex flex-wrap items-center gap-2 text-sm">
            <span className="font-medium">{inst.account}</span>
            <Mono>
              {inst.accountType} · {t("installation {id}", { id: inst.id })}
            </Mono>
            <Badge variant={inst.contents === "write" ? "destructive" : "outline"} className="font-normal">
              {inst.contents === "write" ? t("contents: read and write") : t("contents: read")}
            </Badge>
          </div>
          <ul className="flex flex-col gap-0.5">
            {inst.repositories.map((r) => {
              const users = usage(r)
              return (
                <li key={r} className="flex flex-wrap items-center gap-2">
                  <Mono className="text-foreground">{r}</Mono>
                  <span className="text-muted-foreground text-xs">
                    {users.length ? users.map((b) => b.name).join(", ") : t("unused")}
                  </span>
                </li>
              )
            })}
          </ul>
        </div>
      ))}
      <div className="flex flex-wrap gap-2">
        <Button
          variant="outline"
          size="sm"
          onClick={() =>
            void perform(
              () => actions.checkGitHubApp(),
              (a) => {
                if (!a) return t("The GitHub App was removed")
                const repos = a.installations.reduce((n, i) => n + i.repositories.length, 0)
                return t("{slug}: {installations}, {repositories}", {
                  slug: a.slug,
                  installations: t(a.installations.length === 1 ? "{n} installation" : "{n} installations", {
                    n: a.installations.length,
                  }),
                  repositories: t(repos === 1 ? "{n} repository" : "{n} repositories", { n: repos }),
                })
              },
            )
          }
        >
          <RefreshCwIcon /> {t("Check")}
        </Button>
        <Button variant="outline" size="sm" asChild>
          <a href={`https://github.com/apps/${app.slug}/installations/new`} target="_blank" rel="noreferrer">
            {t("Installations on GitHub")} <ExternalLinkIcon />
          </a>
        </Button>
        <ReplaceKeyDialog app={app} />
        <RegisterDialog current={app} blockedBy={bots.map((b) => b.name)} />
        <RemoveAppButton app={app} usedBy={bots.map((b) => b.name)} />
      </div>
    </div>
  )
}

export function GitHubAppCard() {
  const db = useDB()
  const app = db.githubApp
  const { t } = useI18n()
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          GitHub App <AdminOnly />
        </CardTitle>
        <CardDescription>
          {t(
            "Let bots clone GitHub repositories into their sessions, through one App for all bots. For each session sibot issues tokens that expire in an hour, each limited to one of that bot's repositories and its permission there, and refreshes them before each turn. GitHub enforces those limits, so bots stay apart even though they share the App.",
          )}
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        {app ? (
          <AppBlock app={app} />
        ) : (
          <>
            <p className="text-muted-foreground text-sm">{t("No GitHub App yet: bots can't bind repositories.")}</p>
            <div>
              <RegisterDialog current={null} blockedBy={[]} />
            </div>
          </>
        )}
      </CardContent>
    </Card>
  )
}
