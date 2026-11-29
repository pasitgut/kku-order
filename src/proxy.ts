import { NextRequest, NextResponse } from "next/server";

function enabled(value?: string) {
  return ["1", "true", "yes"].includes((value ?? "").trim().toLowerCase());
}

function privateResponse(response: NextResponse) {
  response.headers.set("Cache-Control", "private, no-store, max-age=0");
  return response;
}

function browserURL(request: NextRequest, pathname: string) {
  let url: URL;
  try {
    url = process.env.WEB_ORIGIN ? new URL(process.env.WEB_ORIGIN) : new URL(request.url);
  } catch {
    url = new URL(request.url);
  }
  if (url.protocol !== "http:" && url.protocol !== "https:") url = new URL(request.url);
  url.pathname = pathname;
  url.search = "";
  url.hash = "";
  return url;
}

async function hasGoogleSession(request: NextRequest) {
  const sessionCookie = request.cookies.get("docflow_session");
  if (!sessionCookie) return false;
  try {
    const response = await fetch(new URL("/api/v1/auth/session", process.env.BACKEND_INTERNAL_URL ?? "http://localhost:8080"), {
      headers: { cookie: `${sessionCookie.name}=${sessionCookie.value}` },
      cache: "no-store",
      signal: AbortSignal.timeout(2000),
    });
    return response.ok;
  } catch {
    return false;
  }
}

export async function proxy(request: NextRequest) {
  const { pathname } = request.nextUrl;
  if (!enabled(process.env.GOOGLE_AUTH_ENABLED) || enabled(process.env.AUTH_REQUIRED)) return NextResponse.next();

  const authenticated = await hasGoogleSession(request);
  if (pathname === "/login") {
    return privateResponse(authenticated ? NextResponse.redirect(browserURL(request, "/")) : NextResponse.next());
  }
  if (pathname === "/") {
    if (authenticated) return privateResponse(NextResponse.next());
    const loginUrl = new URL("/login", request.url);
    loginUrl.search = request.nextUrl.search;
    return privateResponse(NextResponse.rewrite(loginUrl));
  }
  return privateResponse(authenticated ? NextResponse.next() : NextResponse.redirect(browserURL(request, "/")));
}

export const config = {
  matcher: ["/((?!backend|api|_next/static|_next/image|favicon.ico|.*\\..*).*)"],
};
