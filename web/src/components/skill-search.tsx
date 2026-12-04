"use client";

import * as React from "react";
import Link from "next/link";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { toast } from "sonner";
import { t } from "@/i18n";
import { http } from "@/lib/api";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";

const send = <T,>(path: string, method: string, value: unknown) =>
  http<T>(path, { method, body: JSON.stringify(value) });

function useAction() {
  const [busy, setBusy] = React.useState(false);
  const [error, setError] = React.useState("");
  async function action(run: () => Promise<void>) {
    setBusy(true);
    setError("");
    try {
      await run();
    } catch (err) {
      setError(err instanceof Error ? t(err.message) : String(err));
    } finally {
      setBusy(false);
    }
  }
  return { busy, error, action };
}

type SkillHit = { skill: string; path: string; category: string; snippet: string };

export function SkillSearch() {
  const { busy, error, action } = useAction();
  const [query, setQuery] = React.useState("");
  const [category, setCategory] = React.useState("");
  const [hits, setHits] = React.useState<SkillHit[]>([]);
  return (
    <div className="min-w-0 space-y-3">
      {error && <p role="alert" className="text-destructive text-sm">{error}</p>}
      <Card>
        <CardHeader>
          <CardTitle>{t("Skill full-text search")}</CardTitle>
          <CardDescription>
            {t(
              "Index local Markdown skills and references. Manual categories survive reindexing; symlinks and dependency directories are excluded.",
            )}
          </CardDescription>
        </CardHeader>
        <CardContent className="space-y-3">
          <form
            className="flex flex-wrap gap-2"
            onSubmit={(e) => {
              e.preventDefault();
              void action(async () => {
                const r = await http<{ hits: SkillHit[] }>(`/skills/search?q=${encodeURIComponent(query)}`);
                setHits(r.hits);
              });
            }}
          >
            <Input aria-label={t("Skill query")} value={query} onChange={(e) => setQuery(e.target.value)} />
            <Button disabled={busy || !query.trim()}>{t("Search")}</Button>
            <Button
              type="button"
              variant="outline"
              disabled={busy}
              onClick={() =>
                void action(async () => {
                  const r = await send<{ indexed: number }>("/skills/reindex", "POST", {});
                  toast.success(t("Indexed {count} skill documents", { count: r.indexed }));
                })
              }
            >
              {t("Reindex skills")}
            </Button>
          </form>
          <div>
            <Label htmlFor="skill-category">{t("Manual skill category")}</Label>
            <Input id="skill-category" maxLength={100} value={category} onChange={(e) => setCategory(e.target.value)} />
          </div>
          {hits.map((row) => (
            <div key={row.path} className="space-y-2 rounded-md border p-3">
              <Link className="font-medium hover:underline" href="/system/skills">
                {row.skill}
              </Link>
              <p className="text-muted-foreground text-xs">
                {row.path} · {row.category}
              </p>
              <pre className="whitespace-pre-wrap break-words text-sm">{row.snippet}</pre>
              <Button
                size="sm"
                variant="outline"
                disabled={busy || !category.trim()}
                onClick={() =>
                  void action(async () => {
                    await send(`/skills/${encodeURIComponent(row.skill)}/category`, "PUT", { category });
                    setHits((items) => items.map((item) => (item.skill === row.skill ? { ...item, category } : item)));
                  })
                }
              >
                {t("Set category")}
              </Button>
            </div>
          ))}
        </CardContent>
      </Card>
    </div>
  );
}
