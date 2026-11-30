import { FolderGit2Icon, GitBranchIcon, PlusIcon, TriangleAlertIcon, XIcon } from "lucide-react"
import { schemaResolver } from "@/lib/form"
import { Controller, useFieldArray, useForm, useWatch, type UseFormReturn } from "react-hook-form"
import { Link } from "react-router"
import { toast } from "sonner"

import {
  effectiveMountPath,
  newRepository,
  repositoriesFromBot,
  repositoriesSchema,
  repositoriesToBot,
  type RepositoriesValues,
} from "@/components/bot/repositories"
import { EmptyState, Field, Mono } from "@/components/app/common"
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { useI18n } from "@/i18n"
import { actions, perform, useDB } from "@/api/store"
import type { Bot, RepoPermission } from "@/api/types"

const warn = "border-amber-500/50 text-amber-800 dark:text-amber-300 [&>svg]:text-amber-600"
const warnText = "text-amber-800/90 dark:text-amber-300/90"

export function SharedRepositoryWarning({ anyWrite }: { anyWrite: boolean }) {
  const { lang, t } = useI18n()
  return (
    <Alert className={anyWrite ? "border-destructive/60 text-destructive [&>svg]:text-destructive" : warn}>
      <TriangleAlertIcon />
      <AlertTitle>
        {anyWrite
          ? t("A Slack message can get the agent to push to these repositories")
          : t("Everyone who talks to this bot can read these repositories")}
      </AlertTitle>
      <AlertDescription className={anyWrite ? "text-destructive/90" : warnText}>
        <p>
          {t("Every session clones them, so anyone in an allowed channel can ask the agent what's inside.")}
          {anyWrite &&
            t(
              " With write permission, a message can also make the agent commit and push. Give write only to bots whose channels and users you fully trust.",
            )}
        </p>
        <p className="mt-1">
          {lang === "ja" ? (
            <>
              リポジトリの <Mono className="text-inherit">.claude/skills</Mono> にあるスキルもセッションに読み込まれます。
            </>
          ) : (
            <>
              Skills in a repository's <Mono className="text-inherit">.claude/skills</Mono> are loaded into the session
              too.
            </>
          )}
        </p>
      </AlertDescription>
    </Alert>
  )
}

export function RepositoriesTab({ bot }: { bot: Bot }) {
  const current = repositoriesFromBot(bot)
  const form = useForm<RepositoriesValues>({ resolver: schemaResolver(repositoriesSchema), defaultValues: current })
  const { t } = useI18n()
  return (
    <form
      className="flex flex-col gap-6"
      onSubmit={form.handleSubmit(async (v) => {
        const saved = await perform(() => actions.setRepositories(bot.id, repositoriesToBot(v)))
        if (!saved) return
        form.reset(repositoriesFromBot(saved))
        toast.success(t("Repositories saved"), { description: t("New sessions clone them.") })
      })}
    >
      <RepositoriesCard form={form} />
      <div className="flex justify-end gap-2">
        <Button type="button" variant="ghost" disabled={!form.formState.isDirty} onClick={() => form.reset(current)}>
          {t("Discard")}
        </Button>
        <Button type="submit" disabled={!form.formState.isDirty}>
          {t("Save")}
        </Button>
      </div>
    </form>
  )
}

function RepositoriesCard({ form }: { form: UseFormReturn<RepositoriesValues> }) {
  const db = useDB()
  const { lang, t } = useI18n()
  const apps = db.githubApps
  const { control, register, formState, setValue } = form
  const repos = useFieldArray({ control, name: "repositories", keyName: "key" })
  const values = useWatch({ control, name: "repositories" })
  const errors = formState.errors.repositories
  const appId = useWatch({ control, name: "githubAppId" })
  const app = apps.find((a) => a.appId === appId)
  const repoCount = (n: number) => t(n === 1 ? "{n} repository" : "{n} repositories", { n })
  const available = (app?.installations ?? []).flatMap((inst) =>
    inst.repositories.map((fullName) => ({ fullName, installation: inst })),
  )

  return (
    <Card>
      <CardHeader>
        <CardTitle>{t("Repositories")}</CardTitle>
        <CardDescription>
          {t(
            "GitHub repositories cloned into each new session before the agent starts. Optional. A bot uses one GitHub App, so it can only reach what that App is installed on. sibot issues a short-lived token from it for every session, limited to these repositories and permissions.",
          )}
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        {apps.length === 0 ? (
          <EmptyState
            icon={<FolderGit2Icon />}
            title={t("No GitHub App registered")}
            action={
              <Button variant="outline" size="sm" asChild>
                <Link to="/settings">{t("Register it in Settings")}</Link>
              </Button>
            }
          >
            {t("An admin registers a GitHub App first; then repositories it is installed on can be bound here.")}
          </EmptyState>
        ) : (
          <>
            <Field
              label={t("GitHub App")}
              error={formState.errors.githubAppId?.message}
              hint={
                repos.fields.length
                  ? t("Changing the App removes the repositories below: they belong to the current App.")
                  : t("The bot can only bind repositories this App is installed on.")
              }
            >
              <Controller
                control={control}
                name="githubAppId"
                render={({ field }) => (
                  <Select
                    value={field.value === null ? "" : String(field.value)}
                    onValueChange={(id) => {
                      if (Number(id) === field.value) return
                      if (repos.fields.length) {
                        repos.replace([])
                        toast.info(t("Repositories removed"), { description: t("Add them again from the new App.") })
                      }
                      field.onChange(Number(id))
                    }}
                  >
                    <SelectTrigger className="w-full md:w-1/2">
                      <SelectValue placeholder={t("Choose a GitHub App")} />
                    </SelectTrigger>
                    <SelectContent>
                      {apps.map((a) => (
                        <SelectItem key={a.appId} value={String(a.appId)}>
                          {a.slug}{" "}
                          <span className="text-muted-foreground">
                            ·{" "}
                            {repoCount(a.installations.reduce((n, i) => n + i.repositories.length, 0))}
                          </span>
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                )}
              />
            </Field>
            {repos.fields.length > 0 && <SharedRepositoryWarning anyWrite={values?.some((r) => r.permission === "write") ?? false} />}
            {repos.fields.length === 0 && (
              <p className="text-muted-foreground text-sm">
                {t("No repositories: sessions start with an empty workspace.")}
              </p>
            )}
            {repos.fields.map((f, i) => {
              const v = values?.[i]
              const e = errors?.[i]
              const inst = available.find((a) => a.fullName === v?.fullName)?.installation
              return (
                <div key={f.key} className="flex flex-col gap-3 rounded-lg border p-4">
                  <div className="flex items-end gap-2">
                    <div className="grid min-w-0 flex-1 gap-3 md:grid-cols-[1fr_auto]">
                      <Field label={t("Repository")} error={e?.fullName?.message}>
                        <Controller
                          control={control}
                          name={`repositories.${i}.fullName`}
                          render={({ field }) => (
                            <Select
                              value={field.value}
                              onValueChange={(name) => {
                                const a = available.find((x) => x.fullName === name)
                                if (!a) return
                                field.onChange(name)
                                setValue(`repositories.${i}.installationId`, a.installation.id)
                                if (a.installation.contents === "read") setValue(`repositories.${i}.permission`, "read")
                              }}
                            >
                              <SelectTrigger className="w-full font-mono">
                                <SelectValue placeholder={t("Choose a repository")} />
                              </SelectTrigger>
                              <SelectContent>
                                {available.map((a) => (
                                  <SelectItem
                                    key={a.fullName}
                                    value={a.fullName}
                                    className="font-mono"
                                    disabled={values?.some((r, j) => j !== i && r.fullName === a.fullName)}
                                  >
                                    {a.fullName}
                                  </SelectItem>
                                ))}
                              </SelectContent>
                            </Select>
                          )}
                        />
                      </Field>
                      <Field label={t("Permission")}>
                        <Controller
                          control={control}
                          name={`repositories.${i}.permission`}
                          render={({ field }) => (
                            <Select value={field.value} onValueChange={(p) => field.onChange(p as RepoPermission)}>
                              <SelectTrigger className="w-52">
                                <SelectValue />
                              </SelectTrigger>
                              <SelectContent>
                                <SelectItem value="read">{t("Read (clone)")}</SelectItem>
                                <SelectItem value="write" disabled={inst?.contents === "read"}>
                                  {t("Read and write (push)")}
                                </SelectItem>
                              </SelectContent>
                            </Select>
                          )}
                        />
                      </Field>
                    </div>
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon"
                      aria-label={t("Remove repository")}
                      onClick={() => repos.remove(i)}
                    >
                      <XIcon />
                    </Button>
                  </div>
                  <div className="grid gap-3 md:grid-cols-2">
                    <Field label={t("Checkout")} error={e?.checkoutValue?.message}>
                      <div className="flex gap-2">
                        <Controller
                          control={control}
                          name={`repositories.${i}.checkoutType`}
                          render={({ field }) => (
                            <Select value={field.value} onValueChange={field.onChange}>
                              <SelectTrigger className="w-40 shrink-0">
                                <SelectValue />
                              </SelectTrigger>
                              <SelectContent>
                                <SelectItem value="default">{t("Default branch")}</SelectItem>
                                <SelectItem value="branch">{t("Branch")}</SelectItem>
                                <SelectItem value="commit">{t("Commit")}</SelectItem>
                              </SelectContent>
                            </Select>
                          )}
                        />
                        {v?.checkoutType !== "default" && (
                          <Input
                            aria-label={v?.checkoutType === "branch" ? t("Branch name") : t("Commit SHA")}
                            placeholder={v?.checkoutType === "branch" ? "main" : "4f2c9a1e7b3d"}
                            className="min-w-0 font-mono"
                            {...register(`repositories.${i}.checkoutValue`)}
                          />
                        )}
                      </div>
                    </Field>
                    <Field
                      htmlFor={`repo-mount-${i}`}
                      label={t("Mount path")}
                      error={e?.mountPath?.message}
                      hint={
                        v?.fullName ? (
                          lang === "ja" ? (
                            <>
                              <Mono>{effectiveMountPath(v.fullName, v.mountPath)}</Mono> にクローンされます
                            </>
                          ) : (
                            <>
                              Cloned to <Mono>{effectiveMountPath(v.fullName, v.mountPath)}</Mono>
                            </>
                          )
                        ) : (
                          t("Empty: {path}", { path: "/workspace/<repo-name>" })
                        )
                      }
                    >
                      <Input
                        id={`repo-mount-${i}`}
                        placeholder="/workspace/<repo-name>"
                        className="font-mono"
                        {...register(`repositories.${i}.mountPath`)}
                      />
                    </Field>
                  </div>
                </div>
              )
            })}
            {errors?.root?.message && <p className="text-destructive text-xs">{errors.root.message}</p>}
            {errors?.message && <p className="text-destructive text-xs">{errors.message}</p>}
            <div className="flex flex-wrap items-center gap-3">
              <Button
                type="button"
                variant="outline"
                size="sm"
                disabled={!app}
                onClick={() => repos.append(newRepository())}
              >
                <PlusIcon /> {t("Add repository")}
              </Button>
              <span className="text-muted-foreground text-xs">
                {t("Only repositories the chosen App is installed on are listed.")}{" "}
                <Link to="/settings" className="underline">
                  {t("GitHub App settings")}
                </Link>
              </span>
            </div>
          </>
        )}
      </CardContent>
    </Card>
  )
}

export function RepositoryLabel({
  fullName,
  permission,
  checkout,
  via,
}: {
  fullName: string
  permission: RepoPermission
  checkout: string | null
  via?: string
}) {
  const { t } = useI18n()
  return (
    <span className="inline-flex flex-wrap items-center gap-1.5">
      <Mono className="text-foreground">{fullName}</Mono>
      <Badge variant={permission === "write" ? "destructive" : "outline"} className="font-normal">
        {permission}
      </Badge>
      {checkout && (
        <span className="text-muted-foreground inline-flex items-center gap-0.5 text-xs">
          <GitBranchIcon className="size-3" />
          {checkout}
        </span>
      )}
      {via && <span className="text-muted-foreground text-xs">{t("via {via}", { via })}</span>}
    </span>
  )
}
