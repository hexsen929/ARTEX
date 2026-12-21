export interface POCEntry {
  id?: number;
  code: string;
  title: string;
  category: string;
  kind?: string;
  content?: string;
  description?: string;
  usage?: string;
  cve?: string;
  component?: string;
  versions?: string;
  severity?: string;
  language?: string;
  source?: string;
  source_url?: string;
  path?: string;
  filename?: string;
  polarity?: string;
  verified?: boolean;
  verified_note?: string;
  tags?: string;
  hit_count?: number;
  used_on?: string;
  created_at?: string;
  updated_at?: string;
  asset_target?: string;
  engagement_id?: string;
  engagement_name?: string;
  found_by_agent?: string;
  created_by?: string;
  source_finding_id?: number;
  source_evidence_version?: number;
  origin_finding_id?: number;
  has_content?: boolean;
  manual?: boolean;
}
export interface POCStatus {
  total: number;
  verified: number;
  negative: number;
  reused: number;
  categories: string[];
  kinds: string[];
  legacy_import_configured: boolean;
  notice: string;
}
export interface POCResult {
  q: string;
  ammo: POCEntry[];
  playbook: POCEntry[];
  negative: POCEntry[];
  stats: Record<string, number>;
  hint: string;
}
export interface POCConfig { preflight: boolean; backfill: boolean; after: string }
export interface POCQuery {
  q?: string;
  category?: string;
  kind?: string;
  polarity?: string;
  verified?: string;
  limit?: number;
}


export interface KBImportReport {
  imported: number;
  existing_count: number;
  invalid: number;
  missing_content: number;
  dry_run: boolean;
  errors: { index: number; code: string; error: string }[];
}
export interface KBOfflineStatus {
	knowledge_available?: boolean;
	knowledge_count?: number;
  skills_available?: boolean;
  skills_count?: number;
  nuclei_templates_count?: number;
  cve_available: boolean;
  cve_count?: number;
  corpus_available: boolean;
  corpus_count?: number;
  trickest_available?:boolean;
  trickest_count?:number;
  notice: string;
}
export interface KBBackup { name: string; size: number; modified: string }
export interface KBShare { id: string; name: string; created_at: string; expires_at: string; revoked: boolean }
export interface KBDocument { id: number; path: string; title: string; snippet: string; content?: string; sha256?: string; untrusted_reference?: boolean }
