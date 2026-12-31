export class ApiError extends Error {
  status: number;
  constructor(status: number, message: string) {
    super(message);
    this.status = status;
  }
}

type Body = unknown;

async function request<T>(method: string, path: string, body?: Body, headers: Record<string, string> = {}): Promise<T> {
  const init: RequestInit = {
    method,
    credentials: "same-origin",
    // The server requires this header on state-changing requests (CSRF protection).
    headers: { "X-Seekr": "1", ...headers },
  };
  if (body instanceof FormData) {
    init.body = body;
  } else if (body !== undefined) {
    (init.headers as Record<string, string>)["Content-Type"] = "application/json";
    init.body = typeof body === "string" ? body : JSON.stringify(body);
  }
  const res = await fetch("/api" + path, init);
  if (res.status === 204) return undefined as T;
  const text = await res.text();
  let data: unknown = undefined;
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      data = text;
    }
  }
  if (!res.ok) {
    const msg = (data && typeof data === "object" && "error" in data && String((data as { error: string }).error)) || res.statusText;
    if (res.status === 401) window.dispatchEvent(new Event("seekr:unauthorized"));
    throw new ApiError(res.status, String(msg));
  }
  return data as T;
}

export const api = {
  get: <T>(path: string, headers?: Record<string, string>) => request<T>("GET", path, undefined, headers),
  post: <T>(path: string, body?: Body, headers?: Record<string, string>) => request<T>("POST", path, body ?? {}, headers),
  put: <T>(path: string, body: Body) => request<T>("PUT", path, body),
  del: (path: string) => request<void>("DELETE", path),
};

export const enc = encodeURIComponent;

export function mediaUrl(id: string) {
  return `/api/media/${enc(id)}`;
}

export function snapshotAvatarUrl(accountId: string, avatarId: string) {
  return `/api/accounts/${enc(accountId)}/avatars/${enc(avatarId)}`;
}

export function errorMessage(e: unknown): string {
  if (e instanceof Error) return e.message;
  return String(e);
}
