import { z } from "zod"

export const agentFieldsSchema = z.object({
  model: z.string().min(1),
  tools: z.array(z.string()),
  // The bot's part; it may be empty, as sibot's fixed part always follows.
  systemPrompt: z.string().max(100_000),
})

export type AgentFieldValues = z.infer<typeof agentFieldsSchema>
