import { ReportFilters, ReportFormat, filenameFromDisposition, reportQuery } from "./report";

// The default is a same-origin Next.js proxy. In Docker this keeps browser
// requests on the web origin while Next forwards them to the `api` service.
// Set NEXT_PUBLIC_API_URL only when the API is intentionally exposed directly.
const API_URL = (process.env.NEXT_PUBLIC_API_URL ?? "/backend").replace(/\/$/, "");

export type ExtractedField = {
  id: number;
  documentId: number;
  fieldKey: string;
  fieldLabel: string;
  fieldType: string;
  value: string;
  sourceText: string;
  confidence: number;
  pageNo: number;
  boundingBox: string;
  verified: boolean;
  verifiedBy?: string;
  verifiedAt?: string;
  // ระบบหลังบ้านบอกว่าข้อความวันที่อ่านได้หรือไม่ ตามค่าที่บันทึกล่าสุด
  dateStatus?: "read" | "none" | "fromNow" | "unreadable";
  readDate?: string;
};

export type DirectoryCandidate = {
  userId: number;
  fullName: string;
  positionTitle: string;
  score: number;
};

export type Appointment = {
  id: number;
  documentId: number;
  fullName: string;
  confirmedName?: string;
  position: string;
  department: string;
  committeeRole: string;
  responsibilities: string;
  // หน้าที่ที่ผู้ตรวจเขียนเพิ่มเอง บรรทัดละข้อ
  extraDuties?: string;
  directoryUserId?: number;
  directoryUser?: DirectoryUser;
  nameMatchMethod?: string;
  nameMatchScore?: number;
  candidates?: DirectoryCandidate[];
  confidence: number;
  pageNo: number;
  boundingBox: string;
  verified: boolean;
};

export type OCRLine = {
  id: number;
  pageNo: number;
  lineIndex: number;
  text: string;
  confidence: number;
  boundingBox: string;
};

export type OCRPage = {
  id: number;
  pageNo: number;
  imageWidth: number;
  imageHeight: number;
  imageAngle: number;
  rawText: string;
  status: string;
  lines: OCRLine[];
};

export type ApiDocument = {
  id: number;
  title: string;
  originalFilename: string;
  driveWebViewLink?: string;
  sourceType: string;
  mimeType: string;
  orderType: string;
  orderYearBE: number;
  status: string;
  extractionVersion?: string;
  hasPendingExtraction?: boolean;
  orderNo: string;
  committee: string;
  signerName: string;
  signerPosition: string;
  responsibilities: string;
  additionalReferences: string;
  confidentiality: string;
  qualityProfile: string;
  pageCount: number;
  personCount: number;
  fileSizeBytes: number;
  retentionUntil?: string;
  importSource: string;
  processingStage: string;
  extractionAttempts?: number;
  nextAttemptAt?: string | null;
  processingStartedAt?: string;
  processingFinishedAt?: string;
  processingDurationMs: number;
  reviewNotes: string;
  issuedDate?: string;
  effectiveDate?: string;
  expiryDate?: string;
  confidence: number;
  importedBy: string;
  confirmedBy: string;
  confirmedAt?: string;
  cancellationReason?: string;
  cancelledBy?: string;
  cancelledAt?: string;
  ocrProvider: string;
  ocrText: string;
  ocrError: string;
  fields: ExtractedField[];
  appointments: Appointment[];
  ocrPages: OCRPage[];
  revisions?: DocumentRevision[];
  confirmations?: DocumentConfirmation[];
  createdAt: string;
  updatedAt: string;
};

export type DocumentConfirmation = {
  id: number;
  confirmedBy: string;
  confirmedAt: string;
  names: {
    appointmentId: number;
    directoryPersonId: number | null;
    documentName: string;
    prefix: string;
    firstName: string;
    lastName: string;
    position: string;
  }[];
};

export type DocumentRevision = {
  id: number;
  documentId: number;
  fieldKey: string;
  oldValue: string;
  newValue: string;
  changedBy: string;
  changedAt: string;
};

export type Dashboard = {
  total: number;
  processing: number;
  review: number;
  confirmed: number;
  needsReview: number;
  returned: number;
  failed: number;
  expiring: number;
};

export type DirectoryUser = {
  id: number;
  userId: string;
  externalId: string;
  prefix: string;
  username: string;
  fullName: string;
  firstName: string;
  lastName: string;
  gender: string;
  email: string;
  phone: string;
  phoneFormatted: string;
  department: string;
  faculty: string;
  positionTitle: string;
  jobTitle: string;
  positionEn: string;
  positionPrefixEn: string;
  managePosition: string;
  nameEn: string;
  suffixEn: string;
  scopusId: string;
  scholarAuthorId: string;
  labName: string;
  room: string;
  cpWebId: string;
  roleId: number;
  roleName: string;
  role: string;
  isActive: string;
  source: string;
  createdBy: string;
  sourceUpdatedAt: string;
  lastSeenAt?: string;
  syncedAt?: string;
};

export type DirectoryPersonChange = { field: string; oldValue: string; newValue: string };
export type DirectoryPersonRevision = { id: number; personId: number; changes: DirectoryPersonChange[]; changedBy: string; changedAt: string };
export type PositionHolder = { id: number; positionTitle: string; directoryUserId: number; startsOn: string | null; endsOn: string | null; source: string; createdBy: string; createdAt: string; updatedAt: string };

export type SyncRun = { id: number; startedAt: string; completedAt?: string; status: string; fetched: number; created: number; updated: number; unchanged: number; errorMessage?: string };
export type ExpiryNotification = { id: number; documentId: number; appointmentId?: number; noticeType: string; dueAt: string; status: string };

type ListResponse = { data: ApiDocument[]; pagination?: { total: number; page: number; limit: number } };

export class ApiError extends Error {
  constructor(message: string, public readonly status: number, public readonly details: Record<string, unknown> = {}) {
    super(message);
    this.name = "ApiError";
  }
}

// apiResponse ส่งคำขอไป backend และแปลง error เป็น ApiError ภาษาไทย ใช้ร่วมกันทั้ง JSON และไฟล์ดาวน์โหลด
async function apiResponse(path: string, init?: RequestInit): Promise<Response> {
  const response = await fetch(`${API_URL}${path}`, { ...init, credentials: "include", cache: "no-store" });
  if (!response.ok) {
    let message = "ไม่สามารถเชื่อมต่อระบบได้";
    let details: Record<string, unknown> = {};
    try {
      details = await response.json() as Record<string, unknown>;
      message = typeof details.error === "string" ? details.error : message;
    } catch {
      // Keep the Thai fallback when the server does not return JSON.
    }
    throw new ApiError(message, response.status, details);
  }
  return response;
}

async function apiFetch<T>(path: string, init?: RequestInit): Promise<T> {
  return (await apiResponse(path, init)).json() as Promise<T>;
}

export function getApiUrl() {
  return API_URL;
}

export function getDocumentPageImageUrl(id: string | number, page: number) {
  return `${API_URL}/api/v1/documents/${id}/pages/${page}/image`;
}

export async function getDashboard() {
  return apiFetch<{ data: Dashboard }>("/api/v1/dashboard");
}

export async function getDocuments(params: { q?: string; status?: string; page?: number; limit?: number } = {}) {
  const query = new URLSearchParams();
  if (params.q) query.set("q", params.q);
  if (params.status && params.status !== "ALL") query.set("status", params.status);
  if (params.page) query.set("page", String(params.page));
  if (params.limit) query.set("limit", String(params.limit));
  return apiFetch<ListResponse>(`/api/v1/documents${query.size ? `?${query.toString()}` : ""}`);
}

export async function getDocument(id: string | number, previewExtraction = false) {
  return apiFetch<{ data: ApiDocument }>(`/api/v1/documents/${id}${previewExtraction ? "?previewExtraction=true" : ""}`);
}

export async function getDocumentRevisions(id: string | number) {
  return apiFetch<{ data: DocumentRevision[] }>(`/api/v1/documents/${id}/revisions`);
}

export async function getDirectoryUsers(query = "") {
  return apiFetch<{ data: DirectoryUser[] }>(`/api/v1/directory-users${query ? `?q=${encodeURIComponent(query)}` : ""}`);
}

export async function getDirectoryUsersPage(query: string, source: string, page: number) {
  const params = new URLSearchParams({ q: query, source, page: String(page), limit: "25" });
  return apiFetch<{ data: DirectoryUser[]; pagination: { total: number; page: number; limit: number } }>(`/api/v1/directory-users?${params}`);
}

export async function createDirectoryUser(payload: {
  prefix?: string;
  firstName: string;
  lastName: string;
  positionTitle?: string;
  department?: string;
  email?: string;
  phone?: string;
  positions?: { positionTitle: string; startsOn: string; endsOn?: string }[];
  managePosition?: string;
  managePositionSince?: string;
}) {
  return apiFetch<{ data: DirectoryUser; linked: number }>("/api/v1/directory-users", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(payload),
  });
}

export async function updateDirectoryUser(id: number, payload: {
  prefix: string;
  firstName: string;
  lastName: string;
  positionTitle: string;
  department: string;
  email: string;
  phone: string;
}) {
  return apiFetch<{ data: DirectoryUser }>(`/api/v1/directory-users/${id}`, {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(payload),
  });
}

export async function getDirectoryPersonRevisions(id: number) {
  return apiFetch<{ data: DirectoryPersonRevision[] }>(`/api/v1/directory-users/${id}/revisions`);
}

export async function getDirectoryPersonPositions(id: number) {
  return apiFetch<{ data: PositionHolder[] }>(`/api/v1/directory-users/${id}/positions`);
}

export async function addDirectoryPersonPosition(id: number, payload: { positionTitle: string; startsOn: string; endsOn?: string }) {
  return apiFetch<{ data: PositionHolder; linked: number }>(`/api/v1/directory-users/${id}/positions`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(payload),
  });
}

export type VacantPosition = { positionTitle: string; documents: number };

export async function getVacantPositions() {
  return apiFetch<{ data: VacantPosition[] }>("/api/v1/position-holders/vacant");
}

export type CurrentPositionHolder = { positionTitle: string; directoryUserId: number; fullName: string; startsOn: string | null; endsOn: string | null; source: string };

// getCurrentPositionHolders ผู้ดำรงตำแหน่งบริหาร ณ วันนี้ เลือกด้วยกฎเดียวกับที่ผูกแถวโดยตำแหน่งในเอกสาร
export async function getCurrentPositionHolders() {
  return apiFetch<{ data: CurrentPositionHolder[] }>("/api/v1/position-holders/current");
}

export async function setPositionHolder(payload: { positionTitle: string; directoryUserId: number; startsOn: string }) {
  return apiFetch<{ data: { positionTitle: string; directoryUserId: number }; linked: number }>("/api/v1/position-holders", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(payload),
  });
}

export type PersonSummary = { id: number; name: string; position: string; orders: number };
export type NameSummary = { name: string; position: string; orders: number };
export type OrderSuggestion = { id: number; orderNo: string; title: string; issuedDate?: string; status: string };
export type PersonHistoryRow = { documentId: number; orderNo: string; title: string; role: string; issuedDate?: string; expiryDate?: string; state: "ACTIVE" | "EXPIRING" | "EXPIRED" | "CANCELLED" };
export type PersonHistory = { person: PersonSummary & { active: number; expiring: number }; appointments: PersonHistoryRow[] };

export async function getSearchSuggestions(query: string) {
  return apiFetch<{ data: { people: PersonSummary[]; names: NameSummary[]; orders: OrderSuggestion[] } }>(`/api/v1/search/suggest?q=${encodeURIComponent(query)}`);
}

export async function getTopPeople(range: { from?: string; to?: string }) {
  return apiFetch<{ data: PersonSummary[] }>(`/api/v1/search/top-people?${new URLSearchParams(range)}`);
}

export async function getFiscalYearRange() {
  return apiFetch<{ data: { fromYear: number | null } }>("/api/v1/search/fiscal-years");
}

export async function getPersonHistory(id: number, range: { from?: string; to?: string }, activeOnly: boolean) {
  const params = new URLSearchParams(range);
  if (activeOnly) params.set("activeOnly", "1");
  return apiFetch<{ data: PersonHistory }>(`/api/v1/search/people/${id}?${params}`);
}

// getNameHistory ประวัติของชื่อในคำสั่งที่ยังไม่ผูกกับบุคคลในระบบ
export async function getNameHistory(name: string, range: { from?: string; to?: string }, activeOnly: boolean) {
  const params = new URLSearchParams({ name, ...range });
  if (activeOnly) params.set("activeOnly", "1");
  return apiFetch<{ data: PersonHistory }>(`/api/v1/search/names?${params}`);
}

export async function syncDirectoryUsers() {
  return apiFetch<{ data: { fetched: number; created: number; updated: number; unchanged: number } }>("/api/v1/sync/users", { method: "POST" });
}

export async function getSyncRuns() {
  return apiFetch<{ data: SyncRun[] }>("/api/v1/sync/runs");
}

export type AuditLogItem = {
  id: number;
  createdAt: string;
  userId: string;
  userName: string;
  action: string;
  actionLabel: string;
  documentId?: number | null;
  documentTitle: string;
  documentExists: boolean;
  details: string;
};

export type AuditLogPage = { data: AuditLogItem[]; total: number; page: number; pageSize: number };

export async function getAuditLogs(query: string) {
  return apiFetch<AuditLogPage>(`/api/v1/audit-logs?${query}`);
}

export async function getAuditActions() {
  return apiFetch<{ data: { action: string; label: string }[] }>("/api/v1/audit-logs/actions");
}

export async function getExpiryNotifications() {
  return apiFetch<{ data: ExpiryNotification[] }>("/api/v1/notifications/expiry");
}

export async function uploadDocument(file: File, overwrite = false, signal?: AbortSignal) {
  const body = new FormData();
  body.append("file", file);
  body.append("overwrite", String(overwrite));
  return apiFetch<{ data: ApiDocument }>("/api/v1/documents", {
    method: "POST",
    body,
    signal,
  });
}

// แทนที่ไฟล์ต้นฉบับของเอกสารเดิม โดยคงเลขที่เอกสารและประวัติไว้
export async function replaceDocumentFile(id: number, file: File) {
  const body = new FormData();
  body.append("file", file);
  return apiFetch<{ data: ApiDocument; message: string }>(`/api/v1/documents/${id}/file`, {
    method: "POST",
    body,
  });
}

export async function updateDocument(id: number, payload: Record<string, unknown>) {
  return apiFetch<{ data: ApiDocument }>(`/api/v1/documents/${id}`, {
    method: "PATCH",
    body: JSON.stringify(payload),
    headers: { "Content-Type": "application/json" },
  });
}

export async function deleteDocument(id: number) {
  return apiFetch<{ message: string; documentId: number; storageCleanupError?: string }>(`/api/v1/documents/${id}`, {
    method: "DELETE",
  });
}

export async function cancelDocument(id: number, reason: string, replacedByOrderNo = "") {
  return apiFetch<{ data: ApiDocument }>(`/api/v1/documents/${id}/cancel`, {
    method: "POST", headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ reason, replacedByOrderNo }),
  });
}

// downloadReport สร้างไฟล์รายงานจาก backend แล้วบันทึกลงเครื่อง ถ้าสร้างไม่สำเร็จจะได้ข้อความ error ภาษาไทย ไม่ใช่ไฟล์เสีย
export async function downloadReport(format: ReportFormat, filters: ReportFilters) {
  const response = await apiResponse(`/api/v1/reports/appointments?${reportQuery(format, filters)}`);
  const blob = await response.blob();
  const link = document.createElement("a");
  link.href = URL.createObjectURL(blob);
  link.download = filenameFromDisposition(response.headers.get("Content-Disposition"), `รายงานคำสั่งแต่งตั้ง.${format}`);
  document.body.appendChild(link);
  link.click();
  link.remove();
  setTimeout(() => URL.revokeObjectURL(link.href), 1000);
}

// ส่งเอกสารกลับไป "รอตรวจสอบ" เพื่อแก้ไข เอกสารที่ยืนยันแล้วจะออกจากรายงานจนกว่าจะยืนยันใหม่
export async function returnDocument(id: number, note = "") {
  return apiFetch<{ data: ApiDocument }>(`/api/v1/documents/${id}/return`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ note }),
  });
}

export async function getAutoConfirm() {
  return apiFetch<{ data: { enabled: boolean; readyNow: number } }>("/api/v1/settings/auto-confirm");
}

export async function updateAutoConfirm(enabled: boolean) {
  return apiFetch<{ data: { enabled: boolean; confirmed: number } }>("/api/v1/settings/auto-confirm", {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ enabled }),
  });
}

export async function confirmDocument(id: number) {
  return apiFetch<{ data: ApiDocument; message: string }>(`/api/v1/documents/${id}/confirm`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({}),
  });
}

export function formatThaiDate(value?: string) {
  if (!value) return "ไม่ระบุ";
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value.slice(0, 10);
  return new Intl.DateTimeFormat("th-TH", { dateStyle: "medium" }).format(date);
}

export function toDateInput(value?: string) {
  return value ? value.slice(0, 10) : "";
}

export function formatFileSize(bytes: number) {
  if (!bytes) return "-";
  if (bytes < 1024 * 1024) return `${Math.round(bytes / 1024)} KB`;
  return `${(bytes / 1024 / 1024).toFixed(1)} MB`;
}

export function statusLabel(status: string) {
  const labels: Record<string, string> = {
    PROCESSING: "กำลังประมวลผล",
    REVIEW: "รอยืนยัน",
    NEEDS_REVIEW: "รอยืนยัน",
    RETURNED: "รอตรวจสอบ",
    CONFIRMED: "ยืนยันแล้ว",
    CANCELLED: "ยกเลิกแล้ว",
    FAILED: "ประมวลผลไม่สำเร็จ",
  };
  return labels[status] ?? status;
}

export function isAppointmentLinked(appointment: Appointment) {
  return Boolean(appointment.directoryUserId);
}

export type OCRSettings = {
  engine: string;
  apiUrl: string;
  language: string;
  dpi: number;
  maxSide: number;
  preprocess: boolean;
  reviewThreshold: number;
  importEnabled: boolean;
  importSource: "folder" | "drive";
  importIntervalMinutes: number;
  driveFolderUrl: string;
  driveAfterImport: "move" | "keep";
  driveSyncTime: string;
  driveTimezone: string;
};

export type OCRConnectionResult = { status: "ok" | "unauthorized" | "unreachable"; detail: string };

export type SystemSettings = {
  userSyncCron: string;
  userSyncTimezone: string;
  externalUsersHost: string;
  apiKeyConfigured: boolean;
  expiryCron: string;
  smtpHost: string;
  smtpPort: string;
  smtpFrom: string;
  smtpConfigured: boolean;
  importDir: string;
  authRequired: boolean;
  googleAuthEnabled: boolean;
  googleAuthConfigured: boolean;
  googleDriveCredentialsConfigured: boolean;
  googleDriveAccountEmail: string;
  googleDriveFolderConfigured: boolean;
};

export type Me = {
  userId: string;
  role: string;
  displayName: string;
  email: string;
  positionTitle: string;
  department: string;
  directoryUserId?: number;
  hasPhoto: boolean;
  photoVersion: number;
  authMode?: "google";
};

export type MyActivity = {
  stats: { imported: number; confirmed: number; edited: number };
  items: { id: number; action: string; label: string; documentId?: number; documentTitle: string; details: string; createdAt: string }[];
};

export type OCRAPIKeyState = {
  ocrApiKeyConfigured: boolean;
  ocrApiKeySource: "web" | "env" | "none";
  ocrApiKeyHint: string;
  ocrApiKeyWritable: boolean;
};

export async function getOCRSettings() {
  return apiFetch<{ data: OCRSettings } & OCRAPIKeyState>("/api/v1/settings/ocr");
}

export async function saveOCRAPIKey(apiKey: string) {
  return apiFetch<{ ok: boolean }>("/api/v1/settings/ocr/api-key", {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ apiKey }),
  });
}

export async function deleteOCRAPIKey() {
  return apiFetch<{ ok: boolean }>("/api/v1/settings/ocr/api-key", { method: "DELETE" });
}

export async function updateOCRSettings(settings: OCRSettings) {
  return apiFetch<{ data: OCRSettings }>("/api/v1/settings/ocr", {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(settings),
  });
}

export async function testOCRConnection(body: { engine?: string; apiUrl?: string; apiKey?: string }) {
  return apiFetch<{ data: OCRConnectionResult }>("/api/v1/settings/ocr/test", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
}

export async function reprocessDocument(id: number) {
  return apiFetch<{ id: number; processingStage: string }>(`/api/v1/documents/${id}/reprocess`, { method: "POST" });
}

export async function getSystemSettings() {
  return apiFetch<{ data: SystemSettings }>("/api/v1/settings/system");
}

export async function testGoogleDriveConnection(folderUrl: string) {
  return apiFetch<{ data: { folderName: string; accessible: boolean } }>("/api/v1/settings/drive/test", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ folderUrl }),
  });
}

export async function syncGoogleDriveNow() {
  return apiFetch<{ data: { runId: number; status: string } }>("/api/v1/settings/drive/sync", { method: "POST" });
}

export type DriveSyncRun = {
  id: number;
  rootId: string;
  folderName: string;
  status: "RUNNING" | "COMPLETED" | "PARTIAL";
  triggerType: "MANUAL" | "SCHEDULED";
  startedAt: string;
  finishedAt: string | null;
  retryAt: string | null;
  lastError: string;
};

export type DriveAutomationStatus = {
  accountEmail: string;
  credentialsConfigured: boolean;
  nextSyncAt: string | null;
  run: DriveSyncRun | null;
  counts: Record<string, number>;
  folderCounts: Record<string, number>;
  issues: { fileName: string; status: string; attempts: number; lastError: string }[];
  history: DriveSyncRun[];
};

export async function getDriveAutomationStatus() {
  return apiFetch<{ data: DriveAutomationStatus }>("/api/v1/settings/drive/status");
}

export async function getMe() {
  return apiFetch<{ data: Me }>("/api/v1/me");
}

export async function getMyActivity() {
  return apiFetch<{ data: MyActivity }>("/api/v1/me/activity");
}

export function getMyPhotoUrl(version: number) {
  return `${API_URL}/api/v1/me/photo?v=${version}`;
}

export async function uploadMyPhoto(photo: Blob) {
  const body = new FormData();
  body.append("photo", photo, "profile.jpg");
  return apiFetch<{ data: { hasPhoto: boolean; photoVersion: number } }>("/api/v1/me/photo", { method: "PUT", body });
}

export async function deleteMyPhoto() {
  return apiFetch<{ data: { hasPhoto: boolean } }>("/api/v1/me/photo", { method: "DELETE" });
}
