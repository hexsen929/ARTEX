export interface ReferenceDocument {
  id: number;
  task_id: number;
  title: string;
  category: string;
  content?: string;
  file_name: string;
  version: number;
  bytes: number;
  chunks: number;
  indexed: boolean;
}
export interface ReferenceConfig {
  enabled: boolean;
  base_url: string;
  model: string;
  dimension: number;
  has_key: boolean;
  epoch: number;
  vector_available: boolean;
}
export interface ReferenceInfo {
  config: ReferenceConfig;
  pdf_available: boolean;
  max_text_bytes: number;
  max_upload_bytes: number;
  max_library_bytes: number;
}
export interface ReferenceHit {
  doc_id: number;
  version: number;
  chunk: number;
  task_id: number;
  title: string;
  content: string;
  score: number;
}
export interface ReferenceResult { mode: string; notice: string; hits: ReferenceHit[] }
