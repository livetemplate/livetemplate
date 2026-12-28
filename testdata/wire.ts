// Made from the Go types of livetemplate, do not edit. In livetemplate:
//   go test -run TestWireTypes . -update

export const WIRE = 4;

/** A node of the page, or one row of a list. */
export interface TreeNode {
  s?: string[] | number;
  S?: string[][];
  d?: TreeNode[];
  m?: { idKey: string };
  _k?: string;
  /** An array is no node. Without this line, the compiler takes one. */
  length?: never;
  [slot: number]: Slot;
}

export type Slot = string | TreeNode | ListChange[];

/** Remove, update, insert after, append, prepend, order. */
export type ListChange =
  | ["r", string]
  | ["u", string, TreeNode]
  | ["i", string, TreeNode]
  | ["a", TreeNode[], string[]?, { idKey: string }?]
  | ["p", TreeNode[]]
  | ["o", string[]];

export interface ResponseMetadata {
  success: boolean;
  errors: Record<string, string> | null;
  action?: string;
  noMethod?: boolean;
  capabilities?: string[];
  attributes?: string[];
}

export interface UpdateResponse {
  tree: TreeNode;
  meta?: ResponseMetadata;
  title?: string;
  tags?: Record<string, Record<string, string | null>>;
  wire?: number;
  answers?: number;
  reset?: string[];
  read?: string[];
  uploads?: boolean;
  order?: number;
  page?: string;
  place?: number;
  number?: number;
}

export interface TopicErrorEnvelope {
  type: "error";
  code: string;
  topic: string;
}

export interface PongMessage {
  pong: true;
}

export interface ExternalUploadMeta {
  uploader: string;
  url: string;
  fields: Record<string, string> | null;
  headers: Record<string, string> | null;
}

export interface UploadEntryInfo {
  entry_id: string;
  client_name: string;
  valid: boolean;
  error: string;
  auto_upload: boolean;
  mode: string;
  external?: ExternalUploadMeta;
}

export interface UploadStartResponse {
  upload_name: string;
  chunk_size?: number;
  entries: UploadEntryInfo[] | null;
}

export interface UploadProgressMessage {
  type: "upload_progress";
  upload_name: string;
  entry_id: string;
  client_name: string;
  progress: number;
  bytes_recv: number;
  bytes_total: number;
}

export interface CancelUploadResponse {
  type: "upload_cancelled";
  entry_id: string;
  success: boolean;
}

export type ServerMessage =
  | UpdateResponse
  | TopicErrorEnvelope
  | PongMessage
  | UploadStartResponse
  | UploadProgressMessage
  | CancelUploadResponse;

export interface ActionMessage {
  action: string;
  submitter?: string;
  data: Record<string, unknown>;
  n?: number;
  dialog?: boolean;
  reads?: boolean;
}

export interface FileMetadata {
  name: string;
  type: string;
  size: number;
}

export interface UploadStartMessage {
  action: "upload_start";
  upload_name: string;
  files: FileMetadata[];
}

export interface UploadChunkMessage {
  action: "upload_chunk";
  entry_id: string;
  chunk_base64: string;
  offset: number;
  total: number;
}

export interface UploadCompleteMessage {
  action: "upload_complete";
  upload_name: string;
  entry_ids: string[];
  n: number;
}

export interface CompletedEntryMeta {
  client_name: string;
  size: number;
  ref: string;
}

export interface UploadCompleteHTTPMessage {
  action: "upload_complete";
  upload_name: string;
  entries: CompletedEntryMeta[];
}

export interface CancelUploadMessage {
  action: "cancel_upload";
  entry_id: string;
}

export type BrowserMessage =
  | ActionMessage
  | UploadStartMessage
  | UploadChunkMessage
  | UploadCompleteMessage
  | UploadCompleteHTTPMessage
  | CancelUploadMessage;
