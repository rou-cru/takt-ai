import { type CollectionEntry, getCollection } from "astro:content";

type Role = CollectionEntry<"agents">["data"]["role"];

const ROLES: readonly { role: Role; title: string; summary: string }[] = [
  {
    role: "orchestrator",
    title: "Hold the goal",
    summary: "One agent keeps the objective, chooses who is needed and brings their results together.",
  },
  {
    role: "direct_interlocutor",
    title: "Decide with you",
    summary: "When a choice is yours to make, these specialists talk to you directly.",
  },
  {
    role: "planning_author",
    title: "Shape the plan",
    summary: "They research, specify and divide the work so nobody has to guess what done means.",
  },
  {
    role: "execution",
    title: "Make the change",
    summary: "They write code and tests, always in staging and only in the files assigned to them.",
  },
  {
    role: "verification",
    title: "Give a second opinion",
    summary: "They judge work they did not write. Two judges can review the same change without seeing each other.",
  },
  {
    role: "quality_assurance",
    title: "Test the result",
    summary: "They use the finished product, measure it and check that its tests would catch a real fault.",
  },
];

export interface Specialist {
  readonly id: string;
  readonly name: string;
  readonly description: string;
  readonly access: string;
}

/** What the agent may do with staged files, from the grants of its catalog entry. */
export function describeAccess(grants: readonly string[]): string {
  if (grants.includes("consolidate")) return "Moves staged work into your files";
  if (grants.includes("write")) return "Writes in staging";
  if (grants.includes("verify")) return "Reads staged work and issues a verdict";
  if (grants.includes("inspect")) return "Reads the history of staged work";
  return "Never touches staged work";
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
        return {
          id,
          name: names.length > 1 ? "Judges A and B" : (names[0] ?? id),
          description: data.description,
          access: describeAccess(Object.values(data.vfs_capabilities).flat()),
        };
      }),
  }));
}
