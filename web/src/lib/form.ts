import { zodResolver } from "@hookform/resolvers/zod"
import type { FieldValues, Resolver } from "react-hook-form"

// zodResolver's types don't line up with useForm's generic values; the schema
// is what checks them at runtime.
export function schemaResolver<T extends FieldValues>(schema: Parameters<typeof zodResolver>[0]): Resolver<T> {
  return zodResolver(schema) as unknown as Resolver<T>
}
