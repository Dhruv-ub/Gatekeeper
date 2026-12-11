import { FormEvent, lazy, ReactNode, Suspense, useEffect, useRef, useState } from "react";
import { Link, NavLink, Navigate, Outlet, Route, Routes, useLocation } from "react-router-dom";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  Activity, ArrowRight, ArrowUpRight, Check, ChevronDown, CircleHelp,
  CirclePlus, Copy, Gauge, KeyRound, LayoutDashboard, LockKeyhole, LogOut, Menu,
  MoreHorizontal, Radio, Server, ShieldCheck, ShieldPlus, SlidersHorizontal, Sparkles,
  Terminal, X, Zap,
} from "lucide-react";
import {
  createKey, getAdminHealth, getGatewayHealth, getGatewayMetrics, getGatewayStatus, KnownKey,
  readKnownKeys, revokeKey,
} from "./api";
import type { GatewayMetrics } from "./api";
import type { TrafficPoint } from "./TrafficChart";

const TrafficChart = lazy(() => import("./TrafficChart"));

const navigation = [
  { label: "Overview", path: "/", icon: LayoutDashboard },
  { label: "API keys", path: "/keys", icon: KeyRound },
  { label: "Rate limits", path: "/policies", icon: SlidersHorizontal },
  { label: "Analytics", path: "/analytics", icon: Activity },
  { label: "System health", path: "/health", icon: Radio },
];

const pageMeta: Record<string, { title: string; eyebrow: string }> = {
  "/": { title: "Overview", eyebrow: "CONTROL ROOM" },
  "/keys": { title: "API keys", eyebrow: "ACCESS MANAGEMENT" },
  "/policies": { title: "Rate limits", eyebrow: "TRAFFIC POLICIES" },
  "/analytics": { title: "Request analytics", eyebrow: "OBSERVABILITY" },
  "/health": { title: "System health", eyebrow: "INFRASTRUCTURE" },
};

export default function App() {
  const [token, setToken] = useState(() => sessionStorage.getItem("gatekeeper-admin-token") || "");
  const signIn = (value: string) => {
    sessionStorage.setItem("gatekeeper-admin-token", value);
    setToken(value);
  };
  const signOut = () => {
    sessionStorage.removeItem("gatekeeper-admin-token");
    setToken("");
  };

  return (
    <Routes>
      <Route path="/login" element={token ? <Navigate to="/" replace /> : <LoginPage onLogin={signIn} />} />
      <Route element={token ? <DashboardLayout onSignOut={signOut} /> : <Navigate to="/login" replace />}>
        <Route index element={<OverviewPage />} />
        <Route path="keys" element={<KeysPage />} />
        <Route path="policies" element={<PoliciesPage />} />
        <Route path="analytics" element={<AnalyticsPage />} />
        <Route path="health" element={<HealthPage />} />
      </Route>
      <Route path="*" element={<Navigate to={token ? "/" : "/login"} replace />} />
    </Routes>
  );
}

function LoginPage({ onLogin }: { onLogin: (token: string) => void }) {
  const [value, setValue] = useState("");
  const [visible, setVisible] = useState(false);
  const [error, setError] = useState("");
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (value.trim().length < 32) {
      setError("Enter the admin token configured on your Gatekeeper service.");
      return;
    }
    onLogin(value.trim());
  };
  return (
    <main className="login-shell">
      <div className="login-decoration login-decoration-one" />
      <div className="login-decoration login-decoration-two" />
      <div className="login-panel">
        <Brand />
        <div className="login-copy">
          <div className="eyebrow"><span className="eyebrow-dot" /> PRIVATE CONTROL PLANE</div>
          <h1>Good systems<br />start with <span>control.</span></h1>
          <p>Manage your gateway, shape traffic, and keep every service moving.</p>
        </div>
        <form className="login-form" onSubmit={submit}>
          <label htmlFor="admin-token">Admin API token</label>
          <div className="input-with-action">
            <LockKeyhole size={17} />
            <input id="admin-token" type={visible ? "text" : "password"} autoComplete="current-password"
              placeholder="Paste your admin token" value={value}
              onChange={(event) => { setValue(event.target.value); setError(""); }} />
            <button type="button" className="input-action" onClick={() => setVisible(!visible)}>
              {visible ? "Hide" : "Show"}
            </button>
          </div>
          {error && <p className="form-error">{error}</p>}
          <button className="button button-dark login-submit" type="submit">
            Open dashboard <ArrowRight size={16} />
          </button>
          <p className="login-security"><ShieldCheck size={15} /> Stored in this tab · verified on your first admin request.</p>
        </form>
        <div className="login-footer"><span>GATEKEEPER CONSOLE</span><span>SECURE ACCESS</span></div>
      </div>
      <div className="login-side">
        <div className="login-side-top"><span>GATEKEEPER / MANAGEMENT</span><span>01 — 05</span></div>
        <div className="login-art">
          <div className="orbit orbit-one" /><div className="orbit orbit-two" /><div className="orbit orbit-three" />
          <div className="art-center"><ShieldCheck size={42} strokeWidth={1.5} /></div>
          <div className="orbit-node node-a"><Zap size={16} /></div>
          <div className="orbit-node node-b"><Server size={16} /></div>
          <div className="orbit-node node-c"><KeyRound size={16} /></div>
          <span className="art-caption caption-a">TRAFFIC CONTROL</span>
          <span className="art-caption caption-b">DISTRIBUTED BY DESIGN</span>
        </div>
        <div className="login-side-bottom">
          <div><span className="side-index">01</span><p>One clear view<br />of your API edge.</p></div>
          <span className="side-status"><i /> CONTROL PLANE READY</span>
        </div>
      </div>
    </main>
  );
}

function Brand() {
  return (
    <Link to="/" className="brand">
      <span className="brand-mark"><ShieldCheck size={19} strokeWidth={2.25} /></span>
      <span>gatekeeper<span className="brand-period">.</span></span>
    </Link>
  );
}

function DashboardLayout({ onSignOut }: { onSignOut: () => void }) {
  const [menuOpen, setMenuOpen] = useState(false);
  const location = useLocation();
  const page = pageMeta[location.pathname] || pageMeta["/"];
  return (
    <div className="app-shell">
      <aside className={`sidebar ${menuOpen ? "sidebar-open" : ""}`}>
        <div className="sidebar-brand"><Brand /><button className="mobile-close" onClick={() => setMenuOpen(false)} aria-label="Close menu"><X size={18} /></button></div>
        <div className="workspace-switcher">
          <span className="workspace-avatar">G</span>
          <span className="workspace-copy"><strong>Gatekeeper</strong><small>Control plane</small></span>
          <ChevronDown size={15} className="workspace-chevron" />
        </div>
        <div className="nav-heading">WORKSPACE</div>
        <nav className="side-nav">
          {navigation.map(({ label, path, icon: Icon }) => (
            <NavLink key={path} to={path} end={path === "/"} onClick={() => setMenuOpen(false)}
              className={({ isActive }) => `nav-link ${isActive ? "nav-link-active" : ""}`}>
              <Icon size={17} strokeWidth={1.8} /><span>{label}</span>
            </NavLink>
          ))}
        </nav>
        <div className="sidebar-spacer" />
        <div className="sidebar-health">
          <div className="health-pulse"><span /></div>
          <div><strong>Gateway status</strong><span>Health checks available</span></div>
          <Link to="/health" aria-label="View system health"><ArrowRight size={15} /></Link>
        </div>
        <div className="sidebar-bottom">
          <a className="help-link" href="https://github.com/Dhruv-ub/gatekeeper" target="_blank" rel="noreferrer"><CircleHelp size={16} /> Documentation <ArrowUpRight size={13} /></a>
          <button className="profile-button" onClick={onSignOut}>
            <span className="profile-avatar">GK</span>
            <span className="profile-copy"><strong>Admin token</strong><small>Stored for this tab</small></span>
            <LogOut size={15} className="profile-logout" />
          </button>
        </div>
      </aside>
      {menuOpen && <button className="mobile-scrim" onClick={() => setMenuOpen(false)} aria-label="Close navigation" />}
      <main className="main-area">
        <header className="topbar">
          <button className="mobile-menu" onClick={() => setMenuOpen(true)} aria-label="Open menu"><Menu size={20} /></button>
          <div className="breadcrumbs"><span>Workspace</span><span className="breadcrumb-slash">/</span><strong>{page.title}</strong></div>
          <div className="topbar-right">
            <span className="live-indicator"><i /> LIVE ENVIRONMENT</span>
            <span className="topbar-divider" />
            <span className="topbar-date">{new Intl.DateTimeFormat("en", { month: "short", day: "numeric", year: "numeric" }).format(new Date())}</span>
            <span className="topbar-avatar">A</span>
          </div>
        </header>
        <div className="page-scroll"><div className="page-content"><Outlet /></div></div>
      </main>
    </div>
  );
}

function PageHeading({ eyebrow, title, description, action }: { eyebrow: string; title: string; description: string; action?: ReactNode }) {
  return (
    <div className="page-heading">
      <div><div className="eyebrow">{eyebrow}</div><h1>{title}</h1><p>{description}</p></div>
      {action && <div className="heading-action">{action}</div>}
    </div>
  );
}

function OverviewPage() {
  const admin = useQuery({ queryKey: ["health", "admin"], queryFn: getAdminHealth, refetchInterval: 30_000 });
  const gateway = useQuery({ queryKey: ["health", "gateway"], queryFn: getGatewayHealth, refetchInterval: 30_000 });
  const status = useQuery({ queryKey: ["gateway", "status"], queryFn: getGatewayStatus, refetchInterval: 30_000 });
  const metrics = useQuery({ queryKey: ["gateway", "metrics"], queryFn: getGatewayMetrics, refetchInterval: 10_000 });
  const keys = useQuery({ queryKey: ["keys"], queryFn: readKnownKeys });
  const activeKeys = (keys.data || []).filter((key) => !key.revoked).length;
  return (
    <>
      <PageHeading eyebrow="CONTROL ROOM" title="Good morning." description="Your gateway at a glance. Here’s what’s happening across your edge."
        action={<Link className="button button-dark" to="/keys"><CirclePlus size={16} /> Create API key</Link>} />
      <section className="welcome-banner">
        <div className="welcome-orb orb-large" /><div className="welcome-orb orb-small" />
        <div className="welcome-copy">
          <span className="welcome-kicker"><Sparkles size={14} /> YOUR EDGE, UNDER CONTROL</span>
          <h2>Everything in its right place.</h2>
          <p>Manage access, keep traffic predictable, and stay ahead of the curve.</p>
        </div>
        <div className="welcome-right">
          <div className="banner-status"><span className={gateway.isSuccess && gateway.data.status === "ok" ? "status-dot" : "status-dot status-dot-muted"} />
            {gateway.isLoading ? "Checking gateway…" : gateway.isError ? "Gateway unavailable" : gateway.data?.status === "ok" ? "Gateway operational" : "Gateway degraded"}
          </div>
          <Link to="/health" className="banner-link">View system health <ArrowRight size={15} /></Link>
        </div>
      </section>
      <div className="metrics-grid">
        <MetricCard label="Known API keys" value={String(activeKeys).padStart(2, "0")} note="Created in this browser" icon={KeyRound} tone="green" />
        <MetricCard label="Gateway" value={gateway.isLoading ? "…" : gateway.isSuccess ? gateway.data.status === "ok" ? "Healthy" : "Degraded" : "Offline"}
          note={gateway.data?.instance_id || "Health check"} icon={Radio} tone="mint" />
        <MetricCard label="Rate limiting" value={status.isLoading ? "…" : status.data?.rate_limiting.enabled ? "Enabled" : status.isSuccess ? "Disabled" : "—"}
          note={status.data?.rate_limiting.algorithm || "Gateway status"} icon={Gauge} tone="amber" />
        <MetricCard label="Admin API" value={admin.isLoading ? "…" : admin.isSuccess ? "Healthy" : "Unavailable"}
          note="Management service" icon={ShieldCheck} tone="blue" />
      </div>
      <div className="overview-grid">
        <section className="card overview-chart-card">
          <div className="card-heading"><div><span className="card-kicker">TRAFFIC OVERVIEW</span><h3>Request volume</h3></div><span className="select-chip">Last 24 hours <ChevronDown size={14} /></span></div>
          <div className="chart-empty">
            <Suspense fallback={null}><TrafficChart height={213} data={metrics.data ? [{ time: "now", requests: metrics.data.requestsTotal, rateLimited: metrics.data.statusCodes["429"] || 0 }] : []} /></Suspense>
            {!metrics.data && <div className="chart-empty-note"><span className="empty-icon"><Activity size={18} /></span><strong>{metrics.isError ? "Metrics unavailable" : "Collecting request metrics"}</strong>
              <span>{metrics.isError ? metrics.error.message : "The live gateway metrics stream will appear here shortly."}</span></div>}
          </div>
          <div className="chart-legend"><span><i className="legend-dot legend-green" /> Requests</span><span className="chart-source">SOURCE: GATEWAY /METRICS · LIVE</span></div>
        </section>
        <section className="card activity-card">
          <div className="card-heading"><div><span className="card-kicker">YOUR WORKSPACE</span><h3>Quick actions</h3></div><MoreHorizontal size={19} className="muted-icon" /></div>
          <div className="quick-action-list">
            <QuickAction icon={KeyRound} color="green" title="Create an API key" detail="Issue a credential with a custom policy" to="/keys" />
            <QuickAction icon={SlidersHorizontal} color="violet" title="Configure rate limits" detail="Review defaults and per-key policies" to="/policies" />
            <QuickAction icon={Radio} color="blue" title="Check system health" detail="Inspect gateway and admin services" to="/health" />
          </div>
          <div className="activity-footnote"><span className="footnote-badge"><LockKeyhole size={13} /></span>
            <span>Your admin token is only held for this browser tab.</span></div>
        </section>
      </div>
      <section className="card keys-preview">
        <div className="card-heading"><div><span className="card-kicker">ACCESS</span><h3>Recently created keys</h3></div><Link to="/keys" className="text-link">Manage keys <ArrowRight size={14} /></Link></div>
        <KeysTable keys={(keys.data || []).slice(0, 3)} compact inventoryError={keys.isError ? keys.error.message : undefined} />
      </section>
    </>
  );
}

function MetricCard({ label, value, note, icon: Icon, tone }: { label: string; value: string; note: string; icon: typeof KeyRound; tone: string }) {
  return <div className="metric-card"><div className={`metric-icon metric-${tone}`}><Icon size={18} strokeWidth={1.9} /></div>
    <span className="metric-label">{label}</span><strong className="metric-value">{value}</strong><span className="metric-note">{note}</span></div>;
}

function QuickAction({ icon: Icon, color, title, detail, to }: { icon: typeof KeyRound; color: string; title: string; detail: string; to: string }) {
  return <Link to={to} className="quick-action"><span className={`quick-icon quick-${color}`}><Icon size={17} /></span>
    <span className="quick-copy"><strong>{title}</strong><small>{detail}</small></span><ArrowRight size={15} className="quick-arrow" /></Link>;
}

function KeysPage() {
  const queryClient = useQueryClient();
  const keys = useQuery({ queryKey: ["keys"], queryFn: readKnownKeys });
  const [issued, setIssued] = useState<{ token: string; name: string; inventoryWarning?: string } | null>(null);
  const [revokeWarning, setRevokeWarning] = useState("");
  const mutation = useMutation({
    mutationFn: revokeKey,
    onSuccess: (warning, id) => {
      if (warning) setRevokeWarning(warning);
      queryClient.setQueryData<KnownKey[]>(["keys"], (current) =>
        current?.map((key) => key.id === id ? { ...key, revoked: true } : key),
      );
    },
  });
  const list = keys.data || [];
  const active = list.filter((key) => !key.revoked).length;
  return (
    <>
      <PageHeading eyebrow="ACCESS MANAGEMENT" title="API keys" description="Create and revoke credentials for services that connect to your gateway."
        action={<span className="page-count"><span /> {active} active in this browser</span>} />
      <div className="notice notice-warm"><span className="notice-icon"><CircleHelp size={16} /></span>
        <span><strong>Local inventory, not a server-wide list.</strong> The current API cannot list existing keys. This view tracks keys created from this browser only.</span></div>
      {keys.isError && <div className="notice notice-error inventory-error"><CircleHelp size={16} />{keys.error.message}</div>}
      {revokeWarning && <div className="notice notice-error inventory-error"><CircleHelp size={16} />{revokeWarning}</div>}
      <div className="keys-layout">
        <KeyCreateCard onCreated={(key) => setIssued({ token: key.api_key, name: key.name, inventoryWarning: key.inventoryWarning })} />
        <section className="card key-list-card">
          <div className="card-heading key-list-heading"><div><span className="card-kicker">CREDENTIAL INVENTORY</span><h3>Your API keys <span className="count-pill">{list.length}</span></h3></div>
            <button className="icon-button" onClick={() => queryClient.invalidateQueries({ queryKey: ["keys"] })} aria-label="Refresh key list"><Activity size={16} /></button></div>
          <KeysTable keys={list} onRevoke={(id) => mutation.mutate(id)} revokingId={mutation.isPending ? mutation.variables : undefined}
            inventoryError={keys.isError ? keys.error.message : undefined} />
          {mutation.isError && <p className="form-error list-error">{mutation.error.message}</p>}
        </section>
      </div>
      {issued && <IssuedKeyModal name={issued.name} token={issued.token} warning={issued.inventoryWarning} onClose={() => setIssued(null)} />}
    </>
  );
}

function KeyCreateCard({ onCreated }: { onCreated: (key: { api_key: string; name: string; inventoryWarning?: string }) => void }) {
  const queryClient = useQueryClient();
  const [name, setName] = useState("");
  const [limit, setLimit] = useState(100);
  const [window, setWindow] = useState("1m");
  const [burst, setBurst] = useState(100);
  const mutation = useMutation({
    mutationFn: createKey,
    onSuccess: (key) => {
      queryClient.invalidateQueries({ queryKey: ["keys"] });
      onCreated(key);
      setName("");
    },
  });
  const submit = (event: FormEvent) => {
    event.preventDefault();
    mutation.mutate({ name: name.trim(), limit: Number(limit), window, burst: Number(burst) });
  };
  return (
    <section className="card create-card">
      <div className="form-card-icon"><ShieldPlus size={20} /></div>
      <span className="card-kicker">NEW CREDENTIAL</span><h3>Create an API key</h3>
      <p className="card-description">Your secret is shown once. Save it somewhere secure before closing the next screen.</p>
      <form className="create-key-form" onSubmit={submit}>
        <label htmlFor="key-name">Key name</label>
        <input id="key-name" className="text-input" placeholder="e.g. payments-service" maxLength={128} required value={name} onChange={(event) => setName(event.target.value)} />
        <div className="field-row">
          <div><label htmlFor="rate-limit">Request limit</label><div className="input-suffix"><input id="rate-limit" className="text-input" type="number" min={1} required value={limit} onChange={(event) => setLimit(Number(event.target.value))} /><span>/ window</span></div></div>
          <div><label htmlFor="rate-window">Window</label><select id="rate-window" className="text-input select-input" value={window} onChange={(event) => setWindow(event.target.value)}><option value="1s">1 second</option><option value="10s">10 seconds</option><option value="1m">1 minute</option><option value="5m">5 minutes</option><option value="1h">1 hour</option><option value="24h">24 hours</option></select></div>
        </div>
        <label htmlFor="burst-size">Burst capacity</label>
        <input id="burst-size" className="text-input" type="number" min={1} required value={burst} onChange={(event) => setBurst(Number(event.target.value))} />
        {mutation.isError && <p className="form-error">{mutation.error.message}</p>}
        <button className="button button-dark full-button" type="submit" disabled={mutation.isPending}>
          {mutation.isPending ? "Creating key…" : "Create API key"} <ArrowRight size={15} />
        </button>
        <span className="form-footnote"><LockKeyhole size={13} /> Stored as a secure hash on the server</span>
      </form>
    </section>
  );
}

function KeysTable({ keys, compact = false, onRevoke, revokingId, inventoryError }: {
  keys: KnownKey[]; compact?: boolean; onRevoke?: (id: string) => void; revokingId?: string; inventoryError?: string;
}) {
  if (inventoryError) return <div className={`table-empty ${compact ? "table-empty-compact" : ""}`}>
    <span className="empty-icon"><CircleHelp size={18} /></span><strong>Unable to read key inventory</strong><span>{inventoryError}</span></div>;
  if (!keys.length) return <div className={`table-empty ${compact ? "table-empty-compact" : ""}`}><span className="empty-icon"><KeyRound size={18} /></span>
    <strong>No keys created here yet</strong><span>Keys created in this browser will appear here.</span></div>;
  return (
    <div className="table-scroll"><table className="data-table"><thead><tr><th>KEY</th><th>POLICY</th><th>CREATED</th><th>STATUS</th>{onRevoke && <th />}</tr></thead>
      <tbody>{keys.map((key) => <tr key={key.id}><td><div className="key-name-cell"><span className="key-avatar"><KeyRound size={15} /></span><span><strong>{key.name}</strong><small>gk_{key.id.slice(0, 8)}…</small></span></div></td>
        <td><span className="policy-cell">{key.policy.limit}<small> / {key.policy.window} · burst {key.policy.burst}</small></span></td>
        <td className="date-cell">{new Intl.DateTimeFormat("en", { month: "short", day: "numeric", year: "numeric" }).format(new Date(key.createdAt))}</td>
        <td><span className={`table-status ${key.revoked ? "table-status-revoked" : ""}`}><i />{key.revoked ? "Revoked" : "Active"}</span></td>
        {onRevoke && <td className="row-action">{!key.revoked && <button className="revoke-button" disabled={revokingId === key.id} onClick={() => onRevoke(key.id)}>Revoke</button>}</td>}
      </tr>)}</tbody>
    </table></div>
  );
}

function IssuedKeyModal({ name, token, warning, onClose }: { name: string; token: string; warning?: string; onClose: () => void }) {
  const [copied, setCopied] = useState(false);
  const [copyError, setCopyError] = useState("");
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(token);
      setCopied(true);
      setCopyError("");
      window.setTimeout(() => setCopied(false), 1800);
    } catch {
      setCopyError("Clipboard access was denied. Select and copy the key manually.");
    }
  };
  return <div className="modal-backdrop" onMouseDown={(event) => { if (event.target === event.currentTarget) onClose(); }}>
    <section className="issued-modal" role="dialog" aria-modal="true" aria-labelledby="issued-title">
      <button className="modal-close" onClick={onClose} aria-label="Close"><X size={18} /></button>
      <div className="issued-icon"><Check size={22} /></div><span className="card-kicker">KEY CREATED</span><h2 id="issued-title">Keep this one safe.</h2>
      <p>Your key for <strong>{name}</strong> is ready. This secret is shown only once and cannot be recovered.</p>
      <div className="secret-box"><code>{token}</code><button onClick={copy} aria-label="Copy API key">{copied ? <Check size={16} /> : <Copy size={16} />}</button></div>
      {copyError && <p className="form-error">{copyError}</p>}
      {warning && <div className="notice notice-error modal-warning"><CircleHelp size={15} /><span>Key created, but not added to the local inventory: {warning}</span></div>}
      <div className="notice notice-warm modal-warning"><LockKeyhole size={15} /><span>Copy it now and store it in your secrets manager.</span></div>
      <button className="button button-dark full-button" onClick={onClose}>I’ve saved my key <ArrowRight size={15} /></button>
    </section>
  </div>;
}

function PoliciesPage() {
  const status = useQuery({ queryKey: ["gateway", "status"], queryFn: getGatewayStatus, refetchInterval: 30_000 });
  const policy = status.data?.rate_limiting;
  return (
    <>
      <PageHeading eyebrow="TRAFFIC POLICIES" title="Rate limits" description="Shape traffic at the edge with a predictable, per-consumer policy." />
      <div className="policy-hero">
        <div className="policy-hero-copy"><span className="welcome-kicker"><Gauge size={14} /> GLOBAL DEFAULT</span><h2>{status.isLoading ? "Loading policy…" : policy ? `${policy.default_limit.toLocaleString()} <span>requests</span>` : "Policy unavailable"}</h2>
          <p>Default allowance applied when a request doesn’t match a dedicated key policy.</p></div>
        <div className="policy-hero-status"><span className={`status-pill ${policy?.enabled ? "" : "status-pill-off"}`}><i />{policy?.enabled ? "Rate limiting on" : policy ? "Rate limiting off" : "No connection"}</span>
          <div className="policy-hero-detail">{policy?.default_window || "—"} <span>window</span><b>·</b> {policy?.default_burst ?? "—"} <span>burst</span></div></div>
        <div className="policy-hero-art"><div className="speed-ring ring-one" /><div className="speed-ring ring-two" /><div className="speed-center"><Gauge size={27} /></div><span className="speed-dot" /></div>
      </div>
      {status.isError && <div className="notice notice-error"><CircleHelp size={16} />Unable to load gateway defaults: {status.error.message}</div>}
      <div className="policy-grid">
        <section className="card policy-details-card">
          <div className="card-heading"><div><span className="card-kicker">GATEWAY DEFAULTS</span><h3>Current configuration</h3></div><span className="read-only-label">READ ONLY</span></div>
          {policy ? <div className="config-list">
            <ConfigRow icon={Zap} title="Algorithm" description="Distributed rate-limiting strategy" value={formatAlgorithm(policy.algorithm)} />
            <ConfigRow icon={Activity} title="Request limit" description="Maximum requests in each window" value={`${policy.default_limit.toLocaleString()} req`} />
            <ConfigRow icon={Radio} title="Window duration" description="Interval used to reset the allowance" value={policy.default_window} />
            <ConfigRow icon={Gauge} title="Burst capacity" description="Short-lived traffic headroom" value={String(policy.default_burst)} last />
          </div> : <div className="inline-empty">Connect to the gateway to read its configured defaults.</div>}
          <div className="readonly-note"><LockKeyhole size={14} /><span>Global values are set with gateway environment variables.</span></div>
        </section>
        <section className="policy-create-panel">
          <div className="policy-create-art"><div className="policy-create-orbit"><span /><i /><b /></div></div>
          <span className="card-kicker">PER-CONSUMER CONTROL</span><h3>Give each service its own guardrails.</h3>
          <p>Issue an API key with a dedicated limit, window, and burst allowance. The policy is stored with the key and applied at authentication.</p>
          <Link to="/keys" className="button button-light">Create a key policy <ArrowRight size={15} /></Link>
          <div className="policy-create-foot"><ShieldCheck size={15} /> Policies are immutable after key creation.</div>
        </section>
      </div>
      <div className="notice notice-info"><CircleHelp size={16} /><span>Global policy changes require updating <code>RATE_LIMIT_*</code> settings and restarting the gateway. The current admin API does not expose a policy-update endpoint.</span></div>
    </>
  );
}

function ConfigRow({ icon: Icon, title, description, value, last = false }: { icon: typeof KeyRound; title: string; description: string; value: string; last?: boolean }) {
  return <div className={`config-row ${last ? "config-row-last" : ""}`}><span className="config-icon"><Icon size={16} /></span>
    <span className="config-copy"><strong>{title}</strong><small>{description}</small></span><code>{value}</code></div>;
}

function AnalyticsPage() {
  const metrics = useQuery({ queryKey: ["gateway", "metrics"], queryFn: getGatewayMetrics, refetchInterval: 10_000 });
  const [series, setSeries] = useState<TrafficPoint[]>([]);
  const previous = useRef<GatewayMetrics | null>(null);

  useEffect(() => {
    const current = metrics.data;
    if (!current) return;
    const prior = previous.current;
    previous.current = current;
    if (!prior) return;
    setSeries((points) => [...points, {
      time: new Date(current.sampledAt).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit" }),
      requests: Math.max(0, current.requestsTotal - prior.requestsTotal),
      rateLimited: Math.max(0, (current.statusCodes["429"] || 0) - (prior.statusCodes["429"] || 0)),
    }].slice(-36));
  }, [metrics.data]);

  const total = metrics.data?.requestsTotal || 0;
  const successful = metrics.data ? Object.entries(metrics.data.statusCodes)
    .filter(([status]) => Number(status) >= 200 && Number(status) < 400)
    .reduce((sum, [, value]) => sum + value, 0) : 0;
  const rateLimited = metrics.data?.statusCodes["429"] || 0;
  const successRate = total > 0 ? `${((successful / total) * 100).toFixed(1)}%` : "—";
  const averageLatency = metrics.data && metrics.data.durationCount > 0
    ? `${((metrics.data.durationSumSeconds / metrics.data.durationCount) * 1000).toFixed(1)} ms` : "—";
  return (
    <>
      <PageHeading eyebrow="OBSERVABILITY" title="Request analytics" description="Understand traffic patterns and keep an eye on how your edge is performing."
        action={<span className="auto-refresh"><span className="refresh-ring" /> Live · refreshes every 10 sec</span>} />
      <div className={`notice ${metrics.isError ? "notice-error" : "notice-info"} analytics-notice`}><span className="notice-icon"><CircleHelp size={16} /></span><span><strong>{metrics.isError ? "Metrics are unavailable." : "Prometheus-compatible metrics are connected."}</strong> {metrics.isError ? metrics.error.message : `Gateway counters and latency are sampled live. Redis is ${metrics.data?.redisHealthy ? "healthy" : "not yet confirmed healthy"}.`}</span></div>
      <div className="metrics-grid analytics-metrics">
        <MetricCard label="Total requests" value={metrics.isLoading ? "…" : total.toLocaleString()} note="Since this gateway started" icon={Activity} tone="green" />
        <MetricCard label="Success rate" value={metrics.isLoading ? "…" : successRate} note="HTTP 2xx and 3xx responses" icon={Check} tone="mint" />
        <MetricCard label="Rate limited" value={metrics.isLoading ? "…" : rateLimited.toLocaleString()} note="HTTP 429 responses" icon={Gauge} tone="amber" />
        <MetricCard label="Avg. latency" value={metrics.isLoading ? "…" : averageLatency} note="Observed gateway duration" icon={Zap} tone="blue" />
      </div>
      <section className="card analytics-chart-card">
        <div className="card-heading"><div><span className="card-kicker">REQUEST VOLUME</span><h3>Traffic over time</h3></div><div className="chart-legend chart-legend-top"><span><i className="legend-dot legend-green" /> Requests</span><span><i className="legend-dot legend-amber" /> Rate limited</span></div></div>
        <div className="analytics-chart">
           <Suspense fallback={null}><TrafficChart height={324} data={series} /></Suspense>
          {series.length === 0 && <div className="analytics-empty"><span className="empty-icon"><Activity size={19} /></span><strong>{metrics.isError ? "Waiting for a metrics connection" : "Collecting live request samples"}</strong>
            <span>{metrics.isError ? "Check that the gateway is running and that /metrics is reachable." : "The chart appears after two live samples. Grafana provides the retained historical view."}</span>
            <div className="code-chip"><Terminal size={14} /> gateway /metrics</div></div>}
        </div>
      </section>
      <div className="analytics-footnote"><ShieldCheck size={15} /> Values come from the gateway’s Prometheus exposition endpoint; no sample or estimated metrics are shown.</div>
    </>
  );
}

function HealthPage() {
  const admin = useQuery({ queryKey: ["health", "admin"], queryFn: getAdminHealth, refetchInterval: 15_000 });
  const gateway = useQuery({ queryKey: ["health", "gateway"], queryFn: getGatewayHealth, refetchInterval: 15_000 });
  const status = useQuery({ queryKey: ["gateway", "status"], queryFn: getGatewayStatus, refetchInterval: 15_000 });
  const checks = gateway.data?.checks || {};
  return (
    <>
      <PageHeading eyebrow="INFRASTRUCTURE" title="System health" description="Live connectivity checks for the services that keep your API edge running."
        action={<span className="auto-refresh"><span className="refresh-ring" /> Auto-refresh · 15 sec</span>} />
      <div className="health-summary">
        <div className={`health-summary-icon ${gateway.isSuccess && admin.isSuccess ? "health-summary-good" : ""}`}><Activity size={22} /></div>
        <div className="health-summary-copy"><span className="card-kicker">OVERALL STATUS</span><h2>{gateway.isLoading || admin.isLoading ? "Checking services…" : gateway.isSuccess && admin.isSuccess ? "Your services are responding." : "One or more services need attention."}</h2>
          <p>{gateway.isSuccess && admin.isSuccess ? "Last checked just now. Checks refresh automatically." : "Check the connection settings and make sure your services are running."}</p></div>
        <div className={`overall-pill ${gateway.isSuccess && admin.isSuccess ? "overall-pill-good" : gateway.isError || admin.isError ? "overall-pill-bad" : ""}`}><i />
          {gateway.isLoading || admin.isLoading ? "CHECKING" : gateway.isSuccess && admin.isSuccess ? "OPERATIONAL" : "DEGRADED"}</div>
      </div>
      {(gateway.isError || admin.isError) && <div className="notice notice-error"><CircleHelp size={16} /><span>{gateway.isError ? `Gateway: ${gateway.error.message}. ` : ""}{admin.isError ? `Admin API: ${admin.error.message}` : ""}</span></div>}
      <div className="service-grid">
        <ServiceCard title="API Gateway" subtitle="Request routing & rate limiting" icon={Radio} loading={gateway.isLoading}
          error={gateway.isError ? gateway.error.message : undefined} status={gateway.data?.status}
          details={[["Instance", gateway.data?.instance_id || "—"], ["Service", gateway.data?.service || "—"], ["Last check", gateway.data?.timestamp ? new Date(gateway.data.timestamp).toLocaleTimeString() : "—"]]}
          checks={checks} />
        <ServiceCard title="Admin API" subtitle="Key & access management" icon={ShieldCheck} loading={admin.isLoading}
          error={admin.isError ? admin.error.message : undefined} status={admin.data?.status}
          details={[["Service", admin.data?.service || "Admin API"], ["Instance", admin.data?.instance_id || "—"], ["Last check", admin.data?.timestamp ? new Date(admin.data.timestamp).toLocaleTimeString() : "—"]]} />
      </div>
      <section className="card runtime-card">
        <div className="card-heading"><div><span className="card-kicker">RUNTIME DETAILS</span><h3>Gateway configuration</h3></div><span className="read-only-label">LIVE</span></div>
        <div className="runtime-grid">
          <RuntimeValue label="Environment" value={status.data?.env || "—"} />
          <RuntimeValue label="Version" value={status.data?.version || "—"} />
          <RuntimeValue label="Uptime" value={status.data?.uptime || "—"} />
          <RuntimeValue label="Rate-limit algorithm" value={status.data?.rate_limiting.algorithm ? formatAlgorithm(status.data.rate_limiting.algorithm) : "—"} />
        </div>
        <div className="health-coverage-note"><CircleHelp size={14} /> Redis and PostgreSQL checks are reported only when their gateway integrations are enabled.</div>
      </section>
    </>
  );
}

function ServiceCard({ title, subtitle, icon: Icon, loading, error, status, details, checks }: {
  title: string; subtitle: string; icon: typeof KeyRound; loading: boolean; error?: string; status?: string;
  details: [string, string][]; checks?: Record<string, string>;
}) {
  const healthy = !loading && !error && status === "ok";
  return <section className="card service-card"><div className="service-card-top"><span className="service-icon"><Icon size={19} /></span>
    <span className={`service-status ${healthy ? "service-status-good" : error ? "service-status-bad" : ""}`}><i />{loading ? "Checking" : error ? "Unavailable" : status || "Unknown"}</span></div>
    <h3>{title}</h3><p className="service-subtitle">{subtitle}</p>
    <div className="service-details">{details.map(([label, value]) => <div key={label}><span>{label}</span><strong>{value}</strong></div>)}</div>
    {checks && Object.keys(checks).length > 0 && <div className="dependency-checks"><span className="card-kicker">DEPENDENCIES</span>{Object.entries(checks).map(([name, value]) =>
      <div key={name}><span className="dependency-name"><i className={value === "ok" ? "dep-ok" : "dep-bad"} />{name}</span><span className={`dependency-status ${value === "ok" ? "dep-text-ok" : "dep-text-bad"}`}>{value}</span></div>)}</div>}
  </section>;
}

function RuntimeValue({ label, value }: { label: string; value: string }) {
  return <div className="runtime-value"><span>{label}</span><strong>{value}</strong></div>;
}

function formatAlgorithm(value: string) {
  return value.split("_").map((part) => part.charAt(0).toUpperCase() + part.slice(1)).join(" ");
}
