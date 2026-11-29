import { z } from "zod"

export const agentFieldsSchema = z.object({
  model: z.string().min(1),
  tools: z.array(z.string()),
  systemPrompt: z.string().trim().min(1, "Enter a system prompt."),
})

export type AgentFieldValues = z.infer<typeof agentFieldsSchema>
