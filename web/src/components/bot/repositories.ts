import { z } from "zod"

import type { Bot } from "@/mock/types"

const repositorySchema = z
  .object({
    id: z.string(),
    fullName: z.string().min(1, "Choose a repository."),
    installationId: z.number(),
    permission: z.enum(["read", "write"]),
    checkoutType: z.enum(["default", "branch", "commit"]),
    checkoutValue: z.string().trim(),
    mountPath: z
      .string()
      .trim()
      .refine((p) => p === "" || p.startsWith("/"), "Use an absolute path, or leave empty."),
  })
  .superRefine((r, ctx) => {
    if (r.checkoutType === "branch" && !r.checkoutValue)
      ctx.addIssue({ code: "custom", path: ["checkoutValue"], message: "Enter a branch name." })
    if (r.checkoutType === "commit" && !/^[0-9a-f]{7,40}$/.test(r.checkoutValue))
      ctx.addIssue({ code: "custom", path: ["checkoutValue"], message: "Enter a commit SHA (7-40 hex characters)." })
  })

export const repositoriesSchema = z
  .object({
    githubAppId: z.number().nullable(),
    repositories: z.array(repositorySchema),
  })
  .refine((v) => v.repositories.length === 0 || v.githubAppId !== null, {
    path: ["githubAppId"],
    message: "Choose the GitHub App these repositories come from.",
  })
  .refine(
    (v) => new Set(v.repositories.map((r) => effectiveMountPath(r.fullName, r.mountPath))).size === v.repositories.length,
    { path: ["repositories"], message: "Two repositories would be mounted at the same path." },
  )

export type RepositoriesValues = z.infer<typeof repositoriesSchema>
export type RepositoryValues = RepositoriesValues["repositories"][number]

export function effectiveMountPath(fullName: string, mountPath: string) {
  return mountPath.trim() || `/workspace/${fullName.split("/").pop() || "repo"}`
}

export function newRepository(): RepositoryValues {
  return {
    id: `repo_${Math.random().toString(16).slice(2, 10)}`,
    fullName: "",
    installationId: 0,
    permission: "read",
    checkoutType: "default",
    checkoutValue: "",
    mountPath: "",
  }
}

export function repositoriesFromBot(b: Bot): RepositoriesValues {
  return {
    githubAppId: b.githubAppId,
    repositories: b.repositories.map((r) => ({
      id: r.id,
      fullName: r.fullName,
      installationId: r.installationId,
      permission: r.permission,
      checkoutType: r.checkout?.type ?? "default",
      checkoutValue: r.checkout === null ? "" : r.checkout.type === "branch" ? r.checkout.name : r.checkout.sha,
      mountPath: r.mountPath,
    })),
  }
}

export function repositoriesToBot(v: RepositoriesValues): Pick<Bot, "githubAppId" | "repositories"> {
  return {
    githubAppId: v.repositories.length ? v.githubAppId : null,
    repositories: v.repositories.map((r) => ({
      id: r.id,
      fullName: r.fullName,
      installationId: r.installationId,
      permission: r.permission,
      checkout:
        r.checkoutType === "branch"
          ? { type: "branch", name: r.checkoutValue }
          : r.checkoutType === "commit"
            ? { type: "commit", sha: r.checkoutValue }
            : null,
      mountPath: r.mountPath.trim(),
    })),
  }
}
