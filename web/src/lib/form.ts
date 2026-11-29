import { zodResolver } from "@hookform/resolvers/zod"
import type { FieldValues, Resolver } from "react-hook-form"

// The mock skips validation so every screen can be clicked through with any
// input. Set to true to see the checks the real admin UI will run.
export const VALIDATE = false

export function mockResolver<T extends FieldValues>(schema: Parameters<typeof zodResolver>[0]): Resolver<T> {
  if (VALIDATE) return zodResolver(schema) as unknown as Resolver<T>
  return async (values) => ({ values, errors: {} })
}
