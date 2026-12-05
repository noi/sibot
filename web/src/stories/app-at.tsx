import { useMemo } from "react"
import { createMemoryRouter, RouterProvider } from "react-router"

import { routes } from "@/routes"

// The whole admin UI, sidebar included, opened at path ("/bots/<id>?tab=agent").
export function AppAt({ path }: { path: string }) {
  const router = useMemo(() => createMemoryRouter(routes, { initialEntries: [path] }), [path])
  return <RouterProvider router={router} />
}
