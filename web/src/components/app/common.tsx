import { CheckIcon, CopyIcon } from "lucide-react"
import { useState, type ReactNode } from "react"
import { Link } from "react-router"
import { toast } from "sonner"

import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { useI18n } from "@/i18n"
import { cn } from "@/lib/utils"
import type { BotStatus } from "@/api/types"

export function PageHeader({
  title,
  description,
  actions,
  back,
}: {
  title: ReactNode
  description?: ReactNode
  actions?: ReactNode
  back?: { to: string; label: string }
}) {
  return (
    <div className="mb-6 flex flex-col gap-3">
      {back && (
        <Link to={back.to} className="text-muted-foreground hover:text-foreground w-fit text-sm">
          ← {back.label}
        </Link>
      )}
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0">
          <h1 className="text-2xl font-semibold tracking-tight">{title}</h1>
          {description && <div className="text-muted-foreground mt-1 text-sm">{description}</div>}
        </div>
        {actions && <div className="flex flex-wrap gap-2">{actions}</div>}
      </div>
    </div>
  )
}

const statusStyle: Record<BotStatus, string> = {
  running: "bg-emerald-500/15 text-emerald-700 dark:text-emerald-400",
  stopped: "bg-muted text-muted-foreground",
  starting: "bg-amber-500/15 text-amber-700 dark:text-amber-400",
  error: "bg-destructive/15 text-destructive",
}

const statusDot: Record<BotStatus, string> = {
  running: "bg-emerald-500",
  stopped: "bg-muted-foreground",
  starting: "bg-amber-500",
  error: "bg-destructive",
}

export function StatusBadge({ status }: { status: BotStatus }) {
  const { t } = useI18n()
  return (
    <Badge variant="secondary" className={cn("gap-1.5 capitalize", statusStyle[status])}>
      <span className={cn("size-1.5 rounded-full", statusDot[status])} />
      {t(status)}
    </Badge>
  )
}

export function CopyButton({ value, label }: { value: string; label?: string }) {
  const [done, setDone] = useState(false)
  const { t } = useI18n()
  return (
    <Button
      type="button"
      variant="ghost"
      size="icon-xs"
      aria-label={label ?? t("Copy")}
      onClick={() => {
        void navigator.clipboard?.writeText(value).catch(() => {})
        setDone(true)
        toast.success(t("Copied to clipboard"))
        setTimeout(() => setDone(false), 1500)
      }}
    >
      {done ? <CheckIcon /> : <CopyIcon />}
    </Button>
  )
}

export function Mono({ children, className }: { children: ReactNode; className?: string }) {
  return <code className={cn("text-muted-foreground font-mono text-xs", className)}>{children}</code>
}

export function IdText({ id }: { id: string }) {
  const { t } = useI18n()
  return (
    <span className="inline-flex items-center gap-1">
      <Mono>{id}</Mono>
      <CopyButton value={id} label={t("Copy ID")} />
    </span>
  )
}

export function EmptyState({
  icon,
  title,
  children,
  action,
}: {
  icon?: ReactNode
  title: string
  children?: ReactNode
  action?: ReactNode
}) {
  return (
    <div className="flex flex-col items-center justify-center gap-2 rounded-lg border border-dashed px-6 py-10 text-center">
      {icon && <div className="text-muted-foreground [&_svg]:size-8">{icon}</div>}
      <div className="font-medium">{title}</div>
      {children && <div className="text-muted-foreground max-w-md text-sm">{children}</div>}
      {action && <div className="mt-2">{action}</div>}
    </div>
  )
}

export function Field({
  label,
  hint,
  error,
  children,
  htmlFor,
}: {
  label: ReactNode
  hint?: ReactNode
  error?: string
  children: ReactNode
  htmlFor?: string
}) {
  return (
    <div className="flex flex-col gap-1.5">
      <label htmlFor={htmlFor} className="text-sm font-medium">
        {label}
      </label>
      {children}
      {error ? (
        <p className="text-destructive text-xs">{error}</p>
      ) : (
        hint && <p className="text-muted-foreground text-xs">{hint}</p>
      )}
    </div>
  )
}

export function DefinitionList({ items }: { items: [ReactNode, ReactNode][] }) {
  return (
    <dl className="grid grid-cols-1 gap-x-6 gap-y-3 text-sm sm:grid-cols-[max-content_1fr]">
      {items.map(([k, v], i) => (
        <div key={i} className="contents">
          <dt className="text-muted-foreground">{k}</dt>
          <dd className="min-w-0 break-words">{v}</dd>
        </div>
      ))}
    </dl>
  )
}

export function AdminOnly() {
  const { t } = useI18n()
  return (
    <Badge variant="outline" className="text-[10px] font-normal" title={t("Will require the admin role once login lands")}>
      {t("admin only")}
    </Badge>
  )
}
