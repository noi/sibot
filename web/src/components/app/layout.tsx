import {
  BotIcon,
  CheckIcon,
  LanguagesIcon,
  MessagesSquareIcon,
  MoonIcon,
  ScrollTextIcon,
  SettingsIcon,
  SunIcon,
} from "lucide-react"
import { useTheme } from "next-themes"
import { NavLink, Outlet, useLocation } from "react-router"

import { Avatar, AvatarFallback } from "@/components/ui/avatar"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupContent,
  SidebarGroupLabel,
  SidebarHeader,
  SidebarInset,
  SidebarMenu,
  SidebarMenuBadge,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarProvider,
  SidebarTrigger,
} from "@/components/ui/sidebar"
import { useI18n, type Lang } from "@/i18n"
import { useDB } from "@/api/store"
import { FirstLoad } from "@/components/app/load-state"

const slackNav = [
  { to: "/bots", label: "Bots", icon: BotIcon },
  { to: "/threads", label: "Threads", icon: MessagesSquareIcon },
]

function NavGroup({ label, items }: { label: string; items: typeof slackNav }) {
  const { pathname } = useLocation()
  const db = useDB()
  const { t } = useI18n()
  const errors = db.bots.filter((b) => b.status === "error").length
  return (
    <SidebarGroup>
      <SidebarGroupLabel>{t(label)}</SidebarGroupLabel>
      <SidebarGroupContent>
        <SidebarMenu>
          {items.map((it) => (
            <SidebarMenuItem key={it.to}>
              <SidebarMenuButton asChild isActive={pathname.startsWith(it.to)} tooltip={t(it.label)}>
                <NavLink to={it.to}>
                  <it.icon />
                  <span>{t(it.label)}</span>
                </NavLink>
              </SidebarMenuButton>
              {it.to === "/bots" && errors > 0 && (
                <SidebarMenuBadge className="text-destructive">{errors}</SidebarMenuBadge>
              )}
            </SidebarMenuItem>
          ))}
        </SidebarMenu>
      </SidebarGroupContent>
    </SidebarGroup>
  )
}

function AppSidebar() {
  const { pathname } = useLocation()
  const { t } = useI18n()
  return (
    <Sidebar collapsible="icon">
      <SidebarHeader>
        <SidebarMenu>
          <SidebarMenuItem>
            <SidebarMenuButton size="lg" asChild>
              <NavLink to="/bots">
                <div className="bg-primary text-primary-foreground flex aspect-square size-8 items-center justify-center rounded-lg font-bold">
                  s
                </div>
                <div className="grid flex-1 text-left text-sm leading-tight">
                  <span className="font-semibold">sibot</span>
                  <span className="text-muted-foreground text-xs">admin</span>
                </div>
              </NavLink>
            </SidebarMenuButton>
          </SidebarMenuItem>
        </SidebarMenu>
      </SidebarHeader>
      <SidebarContent>
        <NavGroup label="Slack" items={slackNav} />
        <SidebarGroup>
          <SidebarGroupLabel>{t("System")}</SidebarGroupLabel>
          <SidebarGroupContent>
            <SidebarMenu>
              <SidebarMenuItem>
                <SidebarMenuButton asChild isActive={pathname.startsWith("/settings")} tooltip={t("Settings")}>
                  <NavLink to="/settings">
                    <SettingsIcon />
                    <span>{t("Settings")}</span>
                  </NavLink>
                </SidebarMenuButton>
              </SidebarMenuItem>
              <SidebarMenuItem>
                <SidebarMenuButton disabled aria-disabled tooltip={t("Audit log (coming soon)")} className="opacity-50">
                  <ScrollTextIcon />
                  <span>{t("Audit log")}</span>
                </SidebarMenuButton>
                <SidebarMenuBadge>
                  <Badge variant="outline" className="text-[10px] font-normal">
                    {t("soon")}
                  </Badge>
                </SidebarMenuBadge>
              </SidebarMenuItem>
            </SidebarMenu>
          </SidebarGroupContent>
        </SidebarGroup>
      </SidebarContent>
      <SidebarFooter>
        <ConnectionNote />
      </SidebarFooter>
    </Sidebar>
  )
}

// Without a login the admin UI is reached on loopback only; say so, and say
// when sibot can't be reached.
function ConnectionNote() {
  const db = useDB()
  const { t } = useI18n()
  return (
    <p className="text-muted-foreground px-2 text-xs group-data-[collapsible=icon]:hidden">
      {db.error ? <span className="text-destructive">{t("Can't reach sibot: {error}", { error: db.error })}</span> : t("No login yet · loopback only")}
    </p>
  )
}

function ThemeToggle() {
  const { resolvedTheme, setTheme } = useTheme()
  const { t } = useI18n()
  const dark = resolvedTheme === "dark"
  return (
    <Button
      variant="ghost"
      size="icon"
      aria-label={dark ? t("Switch to light mode") : t("Switch to dark mode")}
      onClick={() => setTheme(dark ? "light" : "dark")}
    >
      {dark ? <SunIcon /> : <MoonIcon />}
    </Button>
  )
}

const LANGS: { value: Lang; label: string }[] = [
  { value: "en", label: "English" },
  { value: "ja", label: "日本語" },
]

function LanguageMenu() {
  const { lang, setLang, t } = useI18n()
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button variant="ghost" size="icon" aria-label={t("Language")}>
          <LanguagesIcon />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end">
        {LANGS.map((l) => (
          <DropdownMenuItem key={l.value} onSelect={() => setLang(l.value)}>
            <CheckIcon className={l.value === lang ? "" : "invisible"} />
            {l.label}
          </DropdownMenuItem>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

function UserMenu() {
  const { t } = useI18n()
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button variant="ghost" size="icon" className="rounded-full" aria-label={t("User menu")}>
          <Avatar className="size-7">
            <AvatarFallback className="text-xs">NO</AvatarFallback>
          </Avatar>
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-56">
        <DropdownMenuLabel className="flex flex-col">
          <span>noi</span>
          <span className="text-muted-foreground text-xs font-normal">{t("Role: admin (placeholder)")}</span>
        </DropdownMenuLabel>
        <DropdownMenuSeparator />
        <DropdownMenuItem disabled>{t("Profile (coming soon)")}</DropdownMenuItem>
        <DropdownMenuItem disabled>{t("Sign out (coming soon)")}</DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

export function AppLayout() {
  return (
    <SidebarProvider>
      <AppSidebar />
      <SidebarInset className="min-w-0">
        <header className="bg-background/80 sticky top-0 z-10 flex h-14 items-center gap-2 border-b px-4 backdrop-blur">
          <SidebarTrigger />
          <div className="ml-auto flex items-center gap-1">
            <LanguageMenu />
            <ThemeToggle />
            <UserMenu />
          </div>
        </header>
        <main className="mx-auto w-full max-w-5xl min-w-0 p-4 md:p-6">
          <FirstLoad>
            <Outlet />
          </FirstLoad>
        </main>
      </SidebarInset>
    </SidebarProvider>
  )
}
