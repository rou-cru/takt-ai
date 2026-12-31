import { defineCollection } from "astro:content";
import { glob } from "astro/loaders";
import { z } from "astro/zod";
import { PUBLISHED_DOCS } from "./lib/doc-links";

const docs = defineCollection({
  loader: glob({ base: "../docs", pattern: `{${PUBLISHED_DOCS.join(",")}}.md` }),
});

const agents = defineCollection({
  loader: glob({
    base: "../takt/catalog/assets/agents",
    pattern: "*/agent.yaml",
    generateId: ({ entry }) => entry.split("/")[0] ?? entry,
  }),
  schema: z.object({
    description: z.string(),
    role: z.enum([
      "orchestrator",
      "direct_interlocutor",
      "planning_author",
      "execution",
      "verification",
      "quality_assurance",
    ]),
    display_names: z.record(z.string(), z.string()),
    vfs_capabilities: z.record(z.string(), z.array(z.string())),
  }),
});

/** Limits the harness applies, as shipped. */
const policy = defineCollection({
  loader: glob({ base: "../takt/catalog", pattern: "admission_policy.yaml" }),
  schema: z.object({
    concurrency: z.object({ specialists: z.number() }),
    budgets: z.object({ recovery_failures: z.number() }),
    recovery: z.object({ max_actions: z.number(), max_attempts: z.number() }),
  }),
});

export const collections = { docs, agents, policy };
