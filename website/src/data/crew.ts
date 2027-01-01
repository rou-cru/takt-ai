import { type CollectionEntry, getCollection } from "astro:content";
import type { IconName } from "../lib/icons";

type Role = CollectionEntry<"agents">["data"]["role"];

const ROLES: readonly { role: Role; title: string; summary: string }[] = [
  {
    role: "orchestrator",
    title: "Hold the goal",
    summary: "Selects required specialists and coordinates their deliveries.",
  },
  {
    role: "direct_interlocutor",
    title: "Decide with you",
    summary: "Asks you directly when product or design choices belong to you.",
  },
  {
    role: "planning_author",
    title: "Shape the plan",
    summary: "Turns goals into scenarios, contracts, and a dependency graph.",
  },
  {
    role: "execution",
    title: "Make the change",
    summary: "Writes code and tests in staging, restricted to reserved paths.",
  },
  {
    role: "verification",
    title: "Verify independently",
    summary: "Judges changes written by someone else, including blind dual review.",
  },
  {
    role: "quality_assurance",
    title: "Test the result",
    summary: "Exercises the finished output, measures behavior, and audits tests.",
  },
];

export interface Specialist {
  readonly id: string;
  readonly name: string;
  readonly description: string;
  readonly access: string;
  readonly accessIcon: IconName;
}

/** What the agent may do with staged files, from the grants of its catalog entry. */
export function describeAccess(grants: readonly string[]): { label: string; icon: IconName } {
  if (grants.includes("consolidate")) return { label: "Consolidates staged work to disk", icon: "git-merge" };
  if (grants.includes("write")) return { label: "Writes in staging only", icon: "pen-line" };
  if (grants.includes("verify")) return { label: "Reads staging, issues verdict", icon: "shield-check" };
  if (grants.includes("inspect")) return { label: "Reads staging history", icon: "eye" };
  return { label: "No workspace write access", icon: "lock" };
}

/** The crew as the catalog defines it, grouped by role. */
export async function getCrew() {
  const agents = await getCollection("agents");
  return ROLES.map(({ role, title, summary }) => ({
    role,
    title,
    summary,
    specialists: agents
      .filter((agent) => agent.data.role === role)
      .sort((a, b) => a.id.localeCompare(b.id))
      .map(({ id, data }): Specialist => {
        const names = Object.values(data.display_names).map((name) => name.replaceAll("-", " "));
        const access = describeAccess(Object.values(data.vfs_capabilities).flat());
        return {
          id,
          name: names.length > 1 ? "Judges A and B" : (names[0] ?? id),
          description: data.description,
          access: access.label,
          accessIcon: access.icon,
        };
      }),
  }));
}
