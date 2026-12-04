import { t } from "@/i18n";
import type { Agent } from "@/lib/types";

// Match the shipped value as well as its key; custom display text stays verbatim.
const builtinLabels: Record<string, { name: string; description: string; translatedName: string; translatedDescription: string }> = {
  goals: { name: "Goal Decomposer", description: "Breaks a penetration testing task's goal into several independent, verifiable sub-goals.", translatedName: t("Goal Decomposer"), translatedDescription: t("Breaks a penetration testing task's goal into several independent, verifiable sub-goals.") },
  planner: { name: "Planner", description: "Reads the posture, judges goals, and only adds exploration intents when there is a genuinely uncovered new direction (one planning loop per task).", translatedName: t("Planner"), translatedDescription: t("Reads the posture, judges goals, and only adds exploration intents when there is a genuinely uncovered new direction (one planning loop per task).") },
  mainagent: { name: "Main", description: "Human-machine interface: observes progress and turns human intent into hints or high-priority intents.", translatedName: t("Main"), translatedDescription: t("Human-machine interface: observes progress and turns human intent into hints or high-priority intents.") },
  worker: { name: "Worker", description: "Picks up one intent and executes it, writes discovered facts/vulnerabilities back to the knowledge graph, then stops.", translatedName: t("Worker"), translatedDescription: t("Picks up one intent and executes it, writes discovered facts/vulnerabilities back to the knowledge graph, then stops.") },
  auto: { name: "Auto", description: "Platform operations assistant: manages tasks (create/view/pause/hint) and assets with tools, and can create/modify skills, custom tools, and MCP.", translatedName: t("Auto"), translatedDescription: t("Platform operations assistant: manages tasks (create/view/pause/hint) and assets with tools, and can create/modify skills, custom tools, and MCP.") },
  pentest: { name: "Penetration Testing", description: "Solo pentest agent: single-handedly walks the full chain from recon \u2192 attack surface \u2192 deep exploitation \u2192 verification \u2192 wrap-up, with its own planning, execution, and adversarial verification.", translatedName: t("Penetration Testing"), translatedDescription: t("Solo pentest agent: single-handedly walks the full chain from recon \u2192 attack surface \u2192 deep exploitation \u2192 verification \u2192 wrap-up, with its own planning, execution, and adversarial verification.") },
};

export function agentDisplayName(agent: Agent): string {
  const label = agent.builtin ? builtinLabels[agent.key] : undefined;
  return label && agent.name === label.name ? label.translatedName : agent.name;
}

export function agentDisplayDescription(agent: Agent): string {
  const label = agent.builtin ? builtinLabels[agent.key] : undefined;
  return label && agent.description === label.description ? label.translatedDescription : (agent.description ?? "");
}
