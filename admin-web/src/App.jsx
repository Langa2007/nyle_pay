import { useEffect, useMemo, useState } from 'react';

const API_BASE = (import.meta.env.VITE_API_BASE_URL || '').replace(/\/$/, '');
const SESSION_KEY = 'nylepay_admin_session';

const NAV_ITEMS = [
  ['command', 'Command', 'dashboard'],
  ['transactions', 'Transactions', 'swap'],
  ['customers', 'Customers', 'users'],
  ['merchants', 'Merchants/API', 'building'],
  ['compliance', 'Compliance', 'shield'],
  ['government', 'Government', 'building'],
  ['risk', 'Risk', 'pulse'],
  ['webhooks', 'Webhooks', 'webhook'],
  ['settings', 'Settings', 'settings'],
];

const EMPTY_STATE = {
  metrics: {
    totalUsers: 0,
    totalTransactions: 0,
    completedTransactions: 0,
    pendingTransactions: 0,
    failedTransactions: 0,
    successRate: 0,
    volumeByCurrency: {},
    transactionTypes: {},
    dailyVolume: [],
  },
  transactions: [],
  webhooks: [],
  merchantMetrics: {
    totalMerchants: 0,
    sandboxMerchants: 0,
    pendingApproval: 0,
    liveMerchants: 0,
    suspendedMerchants: 0,
    checkoutSessions: 0,
    failedWebhooks: 0,
    pendingSettlement: 0,
    apiUsers: 0,
    realApiUsers: 0,
    sandboxApiUsers: 0,
    statusBreakdown: {},
  },
  merchants: [],
};

const governmentIssues = [
  { id: 'GOV-2418', authority: 'Office of the Data Protection Commissioner', subject: 'Data subject export review', due: '2026-06-04', status: 'Due soon', owner: 'Privacy' },
  { id: 'GOV-2417', authority: 'High Court of Kenya', subject: 'Court ordered account hold', due: '2026-06-08', status: 'Legal hold active', owner: 'Legal' },
  { id: 'GOV-2412', authority: 'Central Bank of Kenya', subject: 'Monthly route volume filing', due: '2026-06-10', status: 'Preparing', owner: 'Compliance' },
  { id: 'GOV-2408', authority: 'Kenya Revenue Authority', subject: 'Merchant settlement reconciliation', due: '2026-06-15', status: 'Evidence needed', owner: 'Finance' },
];

const gdprRequests = [
  { id: 'DSR-1044', type: 'Access export', requester: 'customer', region: 'EU', due: '2026-06-03', status: 'Identity check' },
  { id: 'DSR-1041', type: 'Erasure review', requester: 'consumer', region: 'KE', due: '2026-06-06', status: 'Legal basis review' },
  { id: 'DSR-1038', type: 'Rectification', requester: 'merchant', region: 'EU', due: '2026-06-09', status: 'Open' },
];

function Icon({ name }) {
  const common = { width: 19, height: 19, viewBox: '0 0 24 24', fill: 'none', stroke: 'currentColor', strokeWidth: 1.9, strokeLinecap: 'round', strokeLinejoin: 'round', 'aria-hidden': 'true' };
  const paths = {
    dashboard: <><rect x="3" y="3" width="7" height="8" rx="1.5" /><rect x="14" y="3" width="7" height="5" rx="1.5" /><rect x="14" y="12" width="7" height="9" rx="1.5" /><rect x="3" y="15" width="7" height="6" rx="1.5" /></>,
    swap: <><path d="M7 7h12l-3-3" /><path d="m19 7-3 3" /><path d="M17 17H5l3 3" /><path d="m5 17 3-3" /></>,
    users: <><path d="M16 21v-2a4 4 0 0 0-4-4H7a4 4 0 0 0-4 4v2" /><circle cx="9.5" cy="7" r="4" /><path d="M22 21v-2a4 4 0 0 0-3-3.87" /><path d="M16 3.13a4 4 0 0 1 0 7.75" /></>,
    shield: <path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10Z" />,
    building: <><path d="M3 21h18" /><path d="M5 21V8l7-5 7 5v13" /><path d="M9 21v-6h6v6" /><path d="M9 10h.01" /><path d="M15 10h.01" /></>,
    pulse: <><path d="M3 12h4l3-8 4 16 3-8h4" /></>,
    webhook: <><path d="M18 16.5A3.5 3.5 0 1 1 14.5 13" /><path d="M6 16.5A3.5 3.5 0 1 0 9.5 13" /><path d="M12 7.5A3.5 3.5 0 1 0 8.5 11" /><path d="M12 11v2" /></>,
    settings: <><path d="M12 15.5A3.5 3.5 0 1 0 12 8a3.5 3.5 0 0 0 0 7.5Z" /><path d="M19.4 15a1.7 1.7 0 0 0 .34 1.88l.04.04a2.05 2.05 0 1 1-2.9 2.9l-.04-.04A1.7 1.7 0 0 0 15 19.4a1.7 1.7 0 0 0-1 .6 1.7 1.7 0 0 0-.4 1.1V21a2.05 2.05 0 1 1-4.1 0v-.06a1.7 1.7 0 0 0-1.1-1.54 1.7 1.7 0 0 0-1.88.34l-.04.04a2.05 2.05 0 1 1-2.9-2.9l.04-.04A1.7 1.7 0 0 0 4.6 15a1.7 1.7 0 0 0-1.6-1H3a2.05 2.05 0 1 1 0-4.1h.06A1.7 1.7 0 0 0 4.6 8.8a1.7 1.7 0 0 0-.34-1.88l-.04-.04a2.05 2.05 0 1 1 2.9-2.9l.04.04A1.7 1.7 0 0 0 9 4.6a1.7 1.7 0 0 0 1-.6 1.7 1.7 0 0 0 .4-1.1V3a2.05 2.05 0 1 1 4.1 0v.06A1.7 1.7 0 0 0 15.6 4.6a1.7 1.7 0 0 0 1.88-.34l.04-.04a2.05 2.05 0 1 1 2.9 2.9l-.04.04A1.7 1.7 0 0 0 19.4 9a1.7 1.7 0 0 0 1.6 1h.06a2.05 2.05 0 1 1 0 4.1H21a1.7 1.7 0 0 0-1.6.9Z" /></>,
    search: <><circle cx="11" cy="11" r="7" /><path d="m20 20-3.2-3.2" /></>,
    lock: <><rect x="4" y="11" width="16" height="10" rx="2" /><path d="M8 11V7a4 4 0 0 1 8 0v4" /></>,
    refresh: <><path d="M21 12a9 9 0 0 1-15.5 6.2" /><path d="M3 12A9 9 0 0 1 18.5 5.8" /><path d="M18 2v4h-4" /><path d="M6 22v-4h4" /></>,
    logout: <><path d="M10 17l5-5-5-5" /><path d="M15 12H3" /><path d="M21 3v18" /></>,
  };
  return <svg {...common}>{paths[name] || paths.dashboard}</svg>;
}

function readSession() {
  try {
    return JSON.parse(sessionStorage.getItem(SESSION_KEY) || 'null');
  } catch {
    return null;
  }
}

function apiUrl(path) {
  return `${API_BASE}${path}`;
}

async function parseResponse(res) {
  const text = await res.text();
  if (!text) return {};
  try {
    return JSON.parse(text);
  } catch {
    return {
      success: false,
      message: `Expected JSON from ${res.url}, got ${res.status} ${res.statusText}. Check that the Spring API is running and Vite is proxying /api.`,
    };
  }
}

function readableFetchError(error) {
  if (error instanceof TypeError) {
    return 'Cannot reach the NylePay API. Start the Spring backend on port 8080 or set VITE_API_BASE_URL / VITE_API_PROXY_TARGET.';
  }
  return error.message || 'Request failed';
}

function money(value, currency = 'KSH') {
  const amount = Number(value || 0);
  return new Intl.NumberFormat('en-KE', {
    style: currency === 'ETH' ? 'decimal' : 'currency',
    currency: currency === 'KSH' ? 'KES' : currency,
    maximumFractionDigits: currency === 'ETH' ? 4 : 0,
  }).format(amount);
}

function shortDate(value) {
  if (!value) return 'Not set';
  return new Intl.DateTimeFormat('en-KE', { month: 'short', day: '2-digit', hour: '2-digit', minute: '2-digit' }).format(new Date(value));
}

function statusClass(status = '') {
  const normalized = status.toLowerCase();
  if (['completed', 'active', 'verified', 'delivered', 'live'].includes(normalized)) return 'good';
  if (['pending', 'processing', 'retrying', 'preparing', 'open', 'sandbox', 'none'].includes(normalized)) return 'watch';
  if (['failed', 'blocked', 'rejected', 'evidence needed', 'suspended', 'gdpr_erased', 'erased'].includes(normalized)) return 'bad';
  if (['frozen', 'legal hold active', 'identity check', 'due soon'].includes(normalized)) return 'hold';
  return 'neutral';
}

function App() {
  const [session, setSession] = useState(() => readSession());
  const [activeView, setActiveView] = useState('command');
  const [query, setQuery] = useState('');
  const [statusFilter, setStatusFilter] = useState('');
  const [loading, setLoading] = useState(false);
  const [toast, setToast] = useState('');
  const [apiMode, setApiMode] = useState('Live');
  const [metrics, setMetrics] = useState(EMPTY_STATE.metrics);
  const [transactions, setTransactions] = useState(EMPTY_STATE.transactions);
  const [webhooks, setWebhooks] = useState(EMPTY_STATE.webhooks);
  const [merchantMetrics, setMerchantMetrics] = useState(EMPTY_STATE.merchantMetrics);
  const [merchants, setMerchants] = useState(EMPTY_STATE.merchants);
  const [selectedUser, setSelectedUser] = useState(null);
  const [selectedMerchant, setSelectedMerchant] = useState(null);
  const [loginState, setLoginState] = useState({ email: '', password: '', loading: false, error: '' });
  const [userSearch, setUserSearch] = useState({ identifierType: 'USER_ID', identifier: '', loading: false });
  const [legalHold, setLegalHold] = useState({ action: 'FREEZE', authority: '', courtOrderReference: '', reason: '', holdUntil: '' });
  const [gdprErasure, setGdprErasure] = useState({ requestReference: '', reason: '' });
  const [transactionRecordQuery, setTransactionRecordQuery] = useState({ identifierType: 'USER_ID', identifier: '', startDate: '', endDate: '', purpose: 'Government request', authorityReference: '' });
  const [transactionRecord, setTransactionRecord] = useState(null);
  const [reversal, setReversal] = useState({ transactionId: '', recipientOutcome: 'RETURN_FUNDS', supportAgentUserId: '', notes: '' });
  const [merchantApproval, setMerchantApproval] = useState({ status: 'ACTIVE', kycStatus: 'VERIFIED', feePercent: '1.5' });

  const token = session?.token;

  const logout = () => {
    sessionStorage.removeItem(SESSION_KEY);
    setSession(null);
  };

  const api = async (path, options = {}) => {
    const res = await fetch(apiUrl(path), {
      ...options,
      headers: {
        'Content-Type': 'application/json',
        ...(token ? { Authorization: `Bearer ${token}` } : {}),
        ...options.headers,
      },
    });
    const json = await parseResponse(res);
    if (res.status === 401 || res.status === 403) {
      logout();
      throw new Error('Session expired');
    }
    if (!res.ok || json.success === false) {
      throw new Error(json.message || 'Request failed');
    }
    return json.data ?? json;
  };

  const loadAdminData = async () => {
    if (!token) return;
    setLoading(true);
    try {
      const [metricData, txData, webhookData, merchantMetricData, merchantData] = await Promise.all([
        api('/api/admin/metrics'),
        api(`/api/admin/transactions?size=50${statusFilter ? `&status=${encodeURIComponent(statusFilter)}` : ''}`),
        api('/api/admin/webhooks/failed?size=20'),
        api('/api/admin/merchants/metrics'),
        api('/api/admin/merchants?size=100'),
      ]);
      setMetrics({ ...EMPTY_STATE.metrics, ...metricData });
      setTransactions(txData.content || []);
      setWebhooks(webhookData.content || []);
      setMerchantMetrics({ ...EMPTY_STATE.merchantMetrics, ...merchantMetricData });
      setMerchants(merchantData.content || []);
      setSelectedMerchant((current) => (merchantData.content || [])[0] || current);
      setApiMode('Live');
    } catch (error) {
      setApiMode('Error');
      setToast(readableFetchError(error));
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    loadAdminData();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [token, statusFilter]);

  const handleLogin = async (event) => {
    event.preventDefault();
    setLoginState((state) => ({ ...state, loading: true, error: '' }));
    try {
      const res = await fetch(apiUrl('/api/auth/login'), {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ email: loginState.email, password: loginState.password }),
      });
      const json = await parseResponse(res);
      if (!res.ok || !json.success) {
        const prefix = res.status === 404 ? 'Admin API route not found.' : `Login failed (${res.status}).`;
        throw new Error(`${prefix} ${json.message || 'Check backend URL and credentials.'}`);
      }
      const nextSession = { ...json.data, signedInAt: new Date().toISOString() };
      sessionStorage.setItem(SESSION_KEY, JSON.stringify(nextSession));
      setSession(nextSession);
    } catch (error) {
      setLoginState((state) => ({ ...state, error: readableFetchError(error) }));
    } finally {
      setLoginState((state) => ({ ...state, loading: false }));
    }
  };

  const updateTransactionStatus = async (id, status) => {
    try {
      await api(`/api/admin/transactions/${id}/status?status=${encodeURIComponent(status)}&notes=${encodeURIComponent('Updated from admin-web console')}`, { method: 'PUT' });
      setTransactions((items) => items.map((item) => (item.id === id ? { ...item, status } : item)));
      setToast(`Transaction #${id} marked ${status}`);
    } catch (error) {
      setToast(readableFetchError(error));
    }
  };

  const submitReversal = async (event) => {
    event.preventDefault();
    try {
      await api(`/api/admin/transactions/${reversal.transactionId}/reversal/resolve`, {
        method: 'POST',
        body: JSON.stringify({
          recipientOutcome: reversal.recipientOutcome,
          supportAgentUserId: reversal.supportAgentUserId ? Number(reversal.supportAgentUserId) : null,
          notes: reversal.notes,
        }),
      });
      setToast(`Reversal review recorded for #${reversal.transactionId}`);
    } catch (error) {
      setToast(readableFetchError(error));
    }
  };

  const submitLegalHold = async (event) => {
    event.preventDefault();
    if (!selectedUser?.userId) return;
    try {
      const body = {
        ...legalHold,
        holdUntil: legalHold.holdUntil ? new Date(legalHold.holdUntil).toISOString().replace('Z', '') : null,
      };
      const result = await api(`/api/admin/users/${selectedUser.userId}/legal-hold`, {
        method: 'POST',
        body: JSON.stringify(body),
      });
      setSelectedUser((user) => ({ ...user, accountStatus: result.accountStatus, legalHold: { authority: result.authority, reference: result.courtOrderReference, until: result.holdUntil } }));
      setToast(`Legal hold updated for user #${selectedUser.userId}`);
    } catch (error) {
      setToast(readableFetchError(error));
    }
  };

  const searchUser = async (event) => {
    event.preventDefault();
    setUserSearch((state) => ({ ...state, loading: true }));
    setSelectedUser(null);
    try {
      const params = new URLSearchParams({
        identifierType: userSearch.identifierType,
        identifier: userSearch.identifier.trim(),
      });
      const result = await api(`/api/admin/users/search?${params.toString()}`);
      setSelectedUser(result);
      setTransactionRecordQuery((state) => ({
        ...state,
        identifierType: userSearch.identifierType,
        identifier: userSearch.identifier.trim(),
      }));
      setToast(`User #${result.userId} found`);
    } catch (error) {
      setToast(readableFetchError(error));
    } finally {
      setUserSearch((state) => ({ ...state, loading: false }));
    }
  };

  const submitGdprErasure = async (event) => {
    event.preventDefault();
    if (!selectedUser?.userId) return;
    try {
      const result = await api('/api/admin/users/gdpr-erasure', {
        method: 'POST',
        body: JSON.stringify({
          identifierType: 'USER_ID',
          identifier: String(selectedUser.userId),
          requestReference: gdprErasure.requestReference,
          reason: gdprErasure.reason,
        }),
      });
      setSelectedUser((user) => ({ ...user, accountStatus: result.status, kycStatus: 'ERASED' }));
      setToast(result.message || `GDPR erasure recorded for user #${result.userId}`);
    } catch (error) {
      setToast(readableFetchError(error));
    }
  };

  const fetchTransactionRecord = async (event) => {
    event.preventDefault();
    try {
      const params = new URLSearchParams({
        identifierType: transactionRecordQuery.identifierType,
        identifier: transactionRecordQuery.identifier.trim(),
        startDate: transactionRecordQuery.startDate,
        endDate: transactionRecordQuery.endDate,
        purpose: transactionRecordQuery.purpose,
      });
      if (transactionRecordQuery.authorityReference.trim()) {
        params.set('authorityReference', transactionRecordQuery.authorityReference.trim());
      }
      const result = await api(`/api/admin/transaction-record?${params.toString()}`);
      setTransactionRecord(result);
      setToast(`Transaction record generated with ${result.recordCount} rows`);
    } catch (error) {
      setToast(readableFetchError(error));
    }
  };

  const retryWebhook = async (id) => {
    try {
      await api(`/api/admin/webhooks/${id}/retry`, { method: 'POST' });
      setWebhooks((items) => items.map((item) => (item.id === id ? { ...item, status: 'RETRYING', attempts: Number(item.attempts || 0) + 1 } : item)));
      setToast(`Webhook retry queued for #${id}`);
    } catch (error) {
      setToast(readableFetchError(error));
    }
  };

  const updateMerchantApproval = async (merchantId, updates) => {
    try {
      const result = await api(`/api/admin/merchants/${merchantId}/approval`, {
        method: 'POST',
        body: JSON.stringify(updates),
      });
      setMerchants((items) => items.map((item) => (item.id === merchantId ? { ...item, ...result } : item)));
      setSelectedMerchant((current) => (current?.id === merchantId ? { ...current, ...result } : current));
      setToast(`Merchant #${merchantId} updated to ${result.status}`);
      loadAdminData();
    } catch (error) {
      setToast(readableFetchError(error));
    }
  };

  const filteredTransactions = useMemo(() => {
    const q = query.toLowerCase();
    return transactions.filter((item) => [item.id, item.transactionCode, item.userId, item.type, item.provider, item.status, item.routeGroup].join(' ').toLowerCase().includes(q));
  }, [query, transactions]);

  const filteredMerchants = useMemo(() => {
    const q = query.toLowerCase();
    return merchants.filter((item) => [item.id, item.userId, item.businessName, item.businessEmail, item.publicKey, item.status, item.kycStatus, item.webhookUrl].join(' ').toLowerCase().includes(q));
  }, [query, merchants]);

  const riskSignals = useMemo(() => {
    const failed = transactions.filter((item) => item.status === 'FAILED').length;
    const pending = transactions.filter((item) => ['PENDING', 'PROCESSING'].includes(item.status)).length;
    return { failed, pending };
  }, [transactions]);

  if (!token) {
    return (
      <main className="auth-shell">
        <section className="auth-panel" aria-labelledby="login-title">
          <div className="brand-mark">NP</div>
          <p className="eyebrow">NylePay Admin</p>
          <h1 id="login-title">Operations console</h1>
          <p className="muted">Sign in with an admin account to oversee compliance, government requests, transaction volume, customers, webhooks, and operational risk.</p>
          <p className="api-hint">API: {API_BASE || '/api through Vite proxy to http://localhost:8080'}</p>
          <form className="login-form" onSubmit={handleLogin}>
            <label>
              Admin email
              <input type="email" value={loginState.email} onChange={(event) => setLoginState((state) => ({ ...state, email: event.target.value }))} autoComplete="email" required />
            </label>
            <label>
              Password
              <input type="password" value={loginState.password} onChange={(event) => setLoginState((state) => ({ ...state, password: event.target.value }))} autoComplete="current-password" required />
            </label>
            {loginState.error && <p className="form-error" role="alert">{loginState.error}</p>}
            <button className="primary-action" type="submit" disabled={loginState.loading}>
              <Icon name="lock" /> {loginState.loading ? 'Signing in' : 'Sign in'}
            </button>
          </form>
        </section>
      </main>
    );
  }

  return (
    <div className="admin-app">
      <aside className="sidebar" aria-label="Admin sections">
        <div className="brand-row">
          <div className="brand-mark">NP</div>
          <div>
            <strong>NylePay</strong>
            <span>Admin Console</span>
          </div>
        </div>
        <nav className="nav-stack">
          {NAV_ITEMS.map(([id, label, icon]) => (
            <button key={id} className={activeView === id ? 'active' : ''} onClick={() => setActiveView(id)} type="button">
              <Icon name={icon} />
              <span>{label}</span>
            </button>
          ))}
        </nav>
        <div className="sidebar-footer">
          <span className={`mode ${apiMode.toLowerCase()}`}>{apiMode} data</span>
          <button className="ghost-action" onClick={logout} type="button"><Icon name="logout" /> Sign out</button>
        </div>
      </aside>

      <main className="workspace">
        <header className="topbar">
          <div>
            <p className="eyebrow">Admin operations</p>
            <h1>{NAV_ITEMS.find(([id]) => id === activeView)?.[1]}</h1>
          </div>
          <label className="global-search">
            <Icon name="search" />
            <input value={query} onChange={(event) => setQuery(event.target.value)} placeholder="Search transactions, merchants, rails, cases" />
          </label>
          <button className="secondary-action" onClick={loadAdminData} disabled={loading} type="button">
            <Icon name="refresh" /> {loading ? 'Refreshing' : 'Refresh'}
          </button>
        </header>

        {toast && (
          <div className="toast" role="status">
            <span>{toast}</span>
            <button type="button" onClick={() => setToast('')} aria-label="Dismiss message">x</button>
          </div>
        )}

        {activeView === 'command' && (
          <section className="view-stack">
            <div className="metric-grid">
              <Metric label="Users" value={Number(metrics.totalUsers || 0).toLocaleString()} detail="Aggregate only; use lawful lookup for details" tone="green" />
              <Metric label="Transactions" value={Number(metrics.totalTransactions || 0).toLocaleString()} detail={`${metrics.successRate || 0}% success rate`} tone="blue" />
              <Metric label="Pending Ops" value={Number(riskSignals.pending).toLocaleString()} detail="Pending and processing flows" tone="amber" />
              <Metric label="Admin Search" value="Scoped" detail="Lookup by user ID, account number, or KYC reference" tone="red" />
            </div>
            <div className="two-column">
              <Panel title="Transaction Volume" subtitle="Seven day completed volume and transaction count">
                <VolumeChart items={metrics.dailyVolume || []} />
              </Panel>
              <Panel title="Control Queues" subtitle="What needs human attention first">
                <QueueList />
              </Panel>
            </div>
            <div className="three-column">
              <Breakdown title="Status Mix" data={{ Completed: metrics.completedTransactions, Pending: metrics.pendingTransactions, Failed: metrics.failedTransactions }} />
              <Breakdown title="Rail Volume" data={metrics.volumeByCurrency} currency />
              <Breakdown title="Transaction Types" data={metrics.transactionTypes} />
            </div>
          </section>
        )}

        {activeView === 'transactions' && (
          <section className="view-stack">
            <div className="toolbar-band">
              <label>
                Status
                <select value={statusFilter} onChange={(event) => setStatusFilter(event.target.value)}>
                  <option value="">All statuses</option>
                  <option value="PENDING">Pending</option>
                  <option value="PROCESSING">Processing</option>
                  <option value="COMPLETED">Completed</option>
                  <option value="FAILED">Failed</option>
                </select>
              </label>
              <span>{filteredTransactions.length} matching transactions</span>
            </div>
            <TransactionTable items={filteredTransactions} onUpdateStatus={updateTransactionStatus} onPick={(id) => setReversal((state) => ({ ...state, transactionId: id }))} />
            <Panel title="Reversal Review" subtitle="Record support decision for a transfer reversal request">
              <form className="form-grid" onSubmit={submitReversal}>
                <label>Transaction ID<input value={reversal.transactionId} onChange={(event) => setReversal((state) => ({ ...state, transactionId: event.target.value }))} required /></label>
                <label>Recipient outcome<select value={reversal.recipientOutcome} onChange={(event) => setReversal((state) => ({ ...state, recipientOutcome: event.target.value }))}><option value="RETURN_FUNDS">Return funds</option><option value="RELEASE_TO_RECIPIENT">Release to recipient</option><option value="ESCALATE">Escalate</option></select></label>
                <label>Support agent user ID<input value={reversal.supportAgentUserId} onChange={(event) => setReversal((state) => ({ ...state, supportAgentUserId: event.target.value }))} /></label>
                <label className="wide">Notes<textarea value={reversal.notes} onChange={(event) => setReversal((state) => ({ ...state, notes: event.target.value }))} placeholder="Reason, customer contact, evidence reviewed" /></label>
                <button className="primary-action" type="submit">Record decision</button>
              </form>
            </Panel>
          </section>
        )}

        {activeView === 'customers' && (
          <section className="view-stack">
            <div className="metric-grid">
              <Metric label="Total users" value={Number(metrics.totalUsers || 0).toLocaleString()} detail="No customer directory exposed" tone="green" />
              <Metric label="Lookup mode" value="Smart" detail="User ID, account number, or KYC reference" tone="blue" />
              <Metric label="GDPR action" value="Anonymize" detail="PII removed, financial records retained" tone="amber" />
              <Metric label="Records" value="Scoped" detail="Identifier and date range required" tone="red" />
            </div>

            <Panel title="Smart User Lookup" subtitle="Search only with a specific identifier and operational purpose">
              <form className="form-grid" onSubmit={searchUser}>
                <label>Identifier type<select value={userSearch.identifierType} onChange={(event) => setUserSearch((state) => ({ ...state, identifierType: event.target.value }))}><option value="USER_ID">User ID</option><option value="ACCOUNT_NUMBER">NylePay account number</option><option value="KYC_REFERENCE">KYC reference</option></select></label>
                <label>Identifier<input value={userSearch.identifier} onChange={(event) => setUserSearch((state) => ({ ...state, identifier: event.target.value }))} placeholder="Exact ID, account number, or KYC reference" required /></label>
                <button className="primary-action" type="submit" disabled={userSearch.loading}>{userSearch.loading ? 'Searching' : 'Search user'}</button>
              </form>
              {selectedUser && <PrivacyUserResult user={selectedUser} />}
            </Panel>

            <Panel title="Legal Hold Control" subtitle="Freeze, block, or release account restrictions for lawful requests">
              {selectedUser ? (
                <div className="selected-user">
                  <strong>User #{selectedUser.userId}</strong>
                  <span>{selectedUser.emailMasked || 'Email hidden'}</span>
                  <Badge status={selectedUser.accountStatus || 'NONE'} />
                </div>
              ) : <p className="muted">Search for a user before applying account restrictions.</p>}
              <form className="form-grid" onSubmit={submitLegalHold}>
                <label>Action<select value={legalHold.action} onChange={(event) => setLegalHold((state) => ({ ...state, action: event.target.value }))}><option value="FREEZE">Freeze</option><option value="BLOCK">Block</option><option value="RELEASE">Release hold</option></select></label>
                <label>Authority<input value={legalHold.authority} onChange={(event) => setLegalHold((state) => ({ ...state, authority: event.target.value }))} placeholder="Court, ODPC, CBK, KRA" required /></label>
                <label>Court or case reference<input value={legalHold.courtOrderReference} onChange={(event) => setLegalHold((state) => ({ ...state, courtOrderReference: event.target.value }))} required /></label>
                <label>Hold until<input type="datetime-local" value={legalHold.holdUntil} onChange={(event) => setLegalHold((state) => ({ ...state, holdUntil: event.target.value }))} /></label>
                <label className="wide">Reason<textarea value={legalHold.reason} onChange={(event) => setLegalHold((state) => ({ ...state, reason: event.target.value }))} required /></label>
                <button className="primary-action" type="submit" disabled={!selectedUser?.userId}>Update legal hold</button>
              </form>
            </Panel>

            <Panel title="GDPR Erasure" subtitle="Remove direct personal identifiers while retaining required financial/audit records">
              <form className="form-grid" onSubmit={submitGdprErasure}>
                <label>Request reference<input value={gdprErasure.requestReference} onChange={(event) => setGdprErasure((state) => ({ ...state, requestReference: event.target.value }))} placeholder="DSR ticket, email ref, or legal basis" required /></label>
                <label className="wide">Reason<textarea value={gdprErasure.reason} onChange={(event) => setGdprErasure((state) => ({ ...state, reason: event.target.value }))} placeholder="Identity verified, lawful retention reviewed, erasure approved by..." required /></label>
                <button className="primary-action" type="submit" disabled={!selectedUser?.userId}>Record GDPR erasure</button>
              </form>
            </Panel>

            <Panel title="Transaction Record" subtitle="Produce a scoped record for government, court, regulator, or user data-access requests">
              <form className="form-grid" onSubmit={fetchTransactionRecord}>
                <label>Identifier type<select value={transactionRecordQuery.identifierType} onChange={(event) => setTransactionRecordQuery((state) => ({ ...state, identifierType: event.target.value }))}><option value="USER_ID">User ID</option><option value="ACCOUNT_NUMBER">NylePay account number</option><option value="KYC_REFERENCE">KYC reference</option></select></label>
                <label>Identifier<input value={transactionRecordQuery.identifier} onChange={(event) => setTransactionRecordQuery((state) => ({ ...state, identifier: event.target.value }))} required /></label>
                <label>Start date<input type="date" value={transactionRecordQuery.startDate} onChange={(event) => setTransactionRecordQuery((state) => ({ ...state, startDate: event.target.value }))} required /></label>
                <label>End date<input type="date" value={transactionRecordQuery.endDate} onChange={(event) => setTransactionRecordQuery((state) => ({ ...state, endDate: event.target.value }))} required /></label>
                <label>Purpose<input value={transactionRecordQuery.purpose} onChange={(event) => setTransactionRecordQuery((state) => ({ ...state, purpose: event.target.value }))} required /></label>
                <label>Authority reference<input value={transactionRecordQuery.authorityReference} onChange={(event) => setTransactionRecordQuery((state) => ({ ...state, authorityReference: event.target.value }))} placeholder="Court order, CBK, ODPC, or support case" /></label>
                <button className="primary-action" type="submit">Generate record</button>
              </form>
              {transactionRecord && <TransactionRecordSummary record={transactionRecord} />}
            </Panel>
          </section>
        )}

        {activeView === 'merchants' && (
          <section className="view-stack">
            <div className="metric-grid">
              <Metric label="API Users" value={Number(merchantMetrics.apiUsers || 0).toLocaleString()} detail="Merchants with issued API credentials" tone="blue" />
              <Metric label="Sandbox" value={Number(merchantMetrics.sandboxApiUsers || merchantMetrics.sandboxMerchants || 0).toLocaleString()} detail="Developer test workspaces" tone="amber" />
              <Metric label="Live APIs" value={Number(merchantMetrics.realApiUsers || merchantMetrics.liveMerchants || 0).toLocaleString()} detail="Approved real-money API users" tone="green" />
              <Metric label="Go Live Queue" value={Number(merchantMetrics.pendingApproval || 0).toLocaleString()} detail="Production approval review" tone="red" />
            </div>

            <div className="two-column">
              <Panel title="Merchant API Estate" subtitle="Sandbox, production, approval, settlement, and webhook health">
                <div className="settings-grid">
                  <Info label="Total merchant records" value={Number(merchantMetrics.totalMerchants || 0).toLocaleString()} />
                  <Info label="Checkout/API sessions" value={Number(merchantMetrics.checkoutSessions || 0).toLocaleString()} />
                  <Info label="Pending settlement" value={money(merchantMetrics.pendingSettlement || 0, 'KSH')} />
                  <Info label="Failed webhooks" value={Number(merchantMetrics.failedWebhooks || 0).toLocaleString()} />
                </div>
              </Panel>
              <Breakdown title="Merchant Status" data={merchantMetrics.statusBreakdown} />
            </div>

            <MerchantTable
              items={filteredMerchants}
              selectedId={selectedMerchant?.id}
              onSelect={(merchant) => {
                setSelectedMerchant(merchant);
                setMerchantApproval({
                  status: merchant.status || 'ACTIVE',
                  kycStatus: merchant.kycStatus || 'VERIFIED',
                  feePercent: String(merchant.feePercent || '1.5'),
                });
              }}
              onApprove={(merchant) => updateMerchantApproval(merchant.id, { status: 'ACTIVE', kycStatus: 'VERIFIED', feePercent: merchant.feePercent || 1.5 })}
              onSuspend={(merchant) => updateMerchantApproval(merchant.id, { status: 'SUSPENDED', kycStatus: merchant.kycStatus || 'PENDING' })}
            />

            <div className="two-column">
              <Panel title="Production Approval" subtitle="Approve real API access after business, KYC, settlement, webhook, and risk checks">
                <div className="selected-user">
                  <strong>{selectedMerchant?.businessName || 'Select a merchant'}</strong>
                  <span>{selectedMerchant?.businessEmail}</span>
                  <Badge status={selectedMerchant?.status || 'NONE'} />
                </div>
                <form
                  className="form-grid"
                  onSubmit={(event) => {
                    event.preventDefault();
                    if (selectedMerchant?.id) updateMerchantApproval(selectedMerchant.id, merchantApproval);
                  }}
                >
                  <label>Status<select value={merchantApproval.status} onChange={(event) => setMerchantApproval((state) => ({ ...state, status: event.target.value }))}><option value="ACTIVE">Approve live APIs</option><option value="PENDING">Keep pending</option><option value="SANDBOX">Sandbox only</option><option value="SUSPENDED">Suspend</option></select></label>
                  <label>KYC<select value={merchantApproval.kycStatus} onChange={(event) => setMerchantApproval((state) => ({ ...state, kycStatus: event.target.value }))}><option value="VERIFIED">Verified</option><option value="PENDING">Pending</option><option value="REJECTED">Rejected</option><option value="NONE">None</option></select></label>
                  <label>Fee percent<input type="number" min="0.1" step="0.1" value={merchantApproval.feePercent} onChange={(event) => setMerchantApproval((state) => ({ ...state, feePercent: event.target.value }))} /></label>
                  <label>Public key<input readOnly value={selectedMerchant?.publicKey || 'No key selected'} /></label>
                  <button className="primary-action" type="submit" disabled={!selectedMerchant?.id}>Save API approval</button>
                </form>
              </Panel>

              <Panel title="Approval Checklist" subtitle="Real API activation should only happen after these controls are clear">
                <Checklist items={['Business registration and beneficial owners reviewed', 'KYC status marked VERIFIED', 'Settlement phone or bank destination verified', 'Webhook URL uses HTTPS and signature validation tested', 'Expected monthly volume and route countries reviewed', 'Sandbox testing history shows valid integration behavior', 'Production public/secret key handling acknowledged']} />
              </Panel>
            </div>
          </section>
        )}

        {activeView === 'compliance' && (
          <section className="view-stack">
            <div className="metric-grid">
              <Metric label="GDPR/DSR cases" value={gdprRequests.length} detail="Export, erasure, rectification" tone="blue" />
              <Metric label="KYC exceptions" value="Scoped" detail="Use smart lookup for user-specific review" tone="amber" />
              <Metric label="Retention checks" value="98%" detail="Data lifecycle coverage" tone="green" />
              <Metric label="Audit gaps" value="2" detail="Manual review required" tone="red" />
            </div>
            <CaseTable title="Data Rights Requests" items={gdprRequests} columns={['id', 'type', 'requester', 'region', 'due', 'status']} />
            <Panel title="Compliance Coverage" subtitle="Current controls mapped to NylePay obligations">
              <div className="control-grid">
                {['Kenya Data Protection Act', 'GDPR lawful basis', 'CBK payment records', 'KYC evidence retention', 'Audit trail access logging', 'No account number recycling'].map((item, index) => (
                  <div className="control-item" key={item}>
                    <span>{String(index + 1).padStart(2, '0')}</span>
                    <strong>{item}</strong>
                    <Badge status={index === 4 ? 'Review' : 'Verified'} />
                  </div>
                ))}
              </div>
            </Panel>
          </section>
        )}

        {activeView === 'government' && (
          <section className="view-stack">
            <CaseTable title="Government And Regulator Issues" items={governmentIssues} columns={['id', 'authority', 'subject', 'due', 'status', 'owner']} />
            <div className="two-column">
              <Panel title="Evidence Pack Checklist" subtitle="Artifacts usually required for lawful requests">
                <Checklist items={['Identity and authority verification', 'Court order or statutory notice reference', 'User profile and account lifecycle', 'Transaction ledger and route metadata', 'Audit access log for disclosed fields', 'Legal basis and retention note']} />
              </Panel>
              <Panel title="Regulatory Reporting" subtitle="Monthly, incident, and ad hoc operational filings">
                <Checklist items={['CBK monthly volume and rail breakdown', 'Suspicious activity escalation handoff', 'Merchant settlement reconciliation', 'Data breach triage and ODPC notice timer', 'Cross-border processing register']} />
              </Panel>
            </div>
          </section>
        )}

        {activeView === 'risk' && (
          <section className="view-stack">
            <div className="metric-grid">
              <Metric label="Failed transactions" value={riskSignals.failed} detail="Requires provider review" tone="red" />
              <Metric label="Pending transactions" value={riskSignals.pending} detail="Check stale pending sweep" tone="amber" />
              <Metric label="Failed webhooks" value={webhooks.length} detail="Merchant notification risk" tone="red" />
              <Metric label="User privacy" value="Scoped" detail="No broad customer directory" tone="blue" />
            </div>
            <Panel title="Route Risk" subtitle="Source and destination rail combinations currently under watch">
              <div className="route-grid">
                {['MPESA_TO_WALLET', 'WALLET_TO_BANK', 'ONCHAIN_TO_WALLET', 'CARD_TO_MERCHANT'].map((route, index) => (
                  <div className="route-item" key={route}>
                    <strong>{route}</strong>
                    <span>{index === 2 ? 'Confirmations delayed' : index === 0 ? 'STK callback variance' : 'Normal limits'}</span>
                    <div className="risk-bar"><i style={{ width: `${index === 2 ? 72 : index === 0 ? 48 : 28}%` }} /></div>
                  </div>
                ))}
              </div>
            </Panel>
          </section>
        )}

        {activeView === 'webhooks' && (
          <section className="view-stack">
            <WebhookTable items={webhooks} onRetry={retryWebhook} />
          </section>
        )}

        {activeView === 'settings' && (
          <section className="view-stack">
            <Panel title="Console Configuration" subtitle="Runtime details for the current browser session">
              <div className="settings-grid">
                <Info label="API base" value={API_BASE || '/api through Vite proxy to http://localhost:8080'} />
                <Info label="Signed in as" value={session.email || session.fullName || 'Admin'} />
                <Info label="Session storage" value="Browser tab only" />
                <Info label="Data mode" value={apiMode} />
              </div>
            </Panel>
            <Panel title="Operational Runbook" subtitle="Recommended first checks when numbers look wrong">
              <Checklist items={['Refresh metrics and compare totals against the transactions table', 'Inspect failed and stale pending provider callbacks', 'Retry failed webhooks after merchant endpoint health is confirmed', 'Apply legal holds only after authority and reference are verified', 'Export evidence from backend audit logs for regulator responses']} />
            </Panel>
          </section>
        )}
      </main>
    </div>
  );
}

function Metric({ label, value, detail, tone }) {
  return <article className={`metric-card ${tone}`}><span>{label}</span><strong>{value}</strong><small>{detail}</small></article>;
}

function Panel({ title, subtitle, children }) {
  return <section className="panel"><div className="panel-heading"><h2>{title}</h2><p>{subtitle}</p></div>{children}</section>;
}

function Badge({ status }) {
  return <span className={`badge ${statusClass(status)}`}>{status || 'UNKNOWN'}</span>;
}

function VolumeChart({ items }) {
  const max = Math.max(...items.map((item) => Number(item.volume || 0)), 1);
  return <div className="volume-chart">{items.map((item) => <div className="bar-wrap" key={item.date}><div className="bar" style={{ height: `${Math.max(12, (Number(item.volume || 0) / max) * 100)}%` }}><span>{money(item.volume || 0, 'KSH')}</span></div><small>{new Date(item.date).toLocaleDateString('en-KE', { weekday: 'short' })}</small></div>)}</div>;
}

function QueueList() {
  const items = [
    ['Government notices', '4 active issues', 'hold'],
    ['Data rights requests', '3 due this week', 'watch'],
    ['Webhook failures', 'Retry after endpoint validation', 'bad'],
    ['Reversal reviews', 'Customer support decisions', 'neutral'],
  ];
  return <div className="queue-list">{items.map(([title, detail, tone]) => <div key={title}><div><strong>{title}</strong><span>{detail}</span></div><Badge status={tone === 'bad' ? 'Failed' : tone === 'hold' ? 'Due soon' : tone === 'watch' ? 'Pending' : 'Open'} /></div>)}</div>;
}

function Breakdown({ title, data = {}, currency = false }) {
  const entries = Object.entries(data || {});
  const total = entries.reduce((sum, [, value]) => sum + Number(value || 0), 0) || 1;
  return <Panel title={title} subtitle="Current backend aggregate"><div className="breakdown-list">{entries.map(([key, value]) => <div key={key}><span>{key}</span><strong>{currency ? money(value, key) : Number(value || 0).toLocaleString()}</strong><i style={{ width: `${Math.max(4, (Number(value || 0) / total) * 100)}%` }} /></div>)}</div></Panel>;
}

function TransactionTable({ items, onUpdateStatus, onPick }) {
  return (
    <div className="table-wrap">
      <table>
        <thead><tr><th>Code</th><th>User</th><th>Route</th><th>Amount</th><th>Status</th><th>Time</th><th>Actions</th></tr></thead>
        <tbody>
          {items.map((item) => (
            <tr key={item.id}>
              <td><strong>{item.transactionCode || `#${item.id}`}</strong><span>{item.type} via {item.provider}</span></td>
              <td>#{item.userId}</td>
              <td><span>{item.sourceRail || 'SOURCE'}</span><span>{item.destinationRail || item.routeGroup || 'DESTINATION'}</span></td>
              <td>{money(item.amount, item.currency)}</td>
              <td><Badge status={item.status} /></td>
              <td>{shortDate(item.timestamp)}</td>
              <td className="row-actions"><button type="button" onClick={() => onPick(item.id)}>Review</button><button type="button" onClick={() => onUpdateStatus(item.id, 'COMPLETED')}>Complete</button><button type="button" onClick={() => onUpdateStatus(item.id, 'FAILED')}>Fail</button></td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function PrivacyUserResult({ user }) {
  return (
    <div className="privacy-result">
      <Info label="User ID" value={`#${user.userId}`} />
      <Info label="Account status" value={user.accountStatus || 'UNKNOWN'} />
      <Info label="KYC status" value={user.kycStatus || 'UNKNOWN'} />
      <Info label="Account number" value={user.accountNumberMasked || 'Not exposed'} />
      <Info label="Email" value={user.emailMasked || 'Not exposed'} />
      <Info label="M-Pesa" value={user.mpesaMasked || 'Not exposed'} />
      <Info label="Bank account" value={user.hasBankAccount ? 'Present' : 'Not present'} />
      <Info label="Crypto address" value={user.hasCryptoAddress ? 'Present' : 'Not present'} />
    </div>
  );
}

function TransactionRecordSummary({ record }) {
  return (
    <div className="record-result">
      <div className="settings-grid">
        <Info label="Generated" value={shortDate(record.generatedAt)} />
        <Info label="Purpose" value={record.purpose} />
        <Info label="Authority reference" value={record.authorityReference || 'Not supplied'} />
        <Info label="Rows" value={Number(record.recordCount || 0).toLocaleString()} />
      </div>
      <div className="three-column compact">
        <Breakdown title="Record Status" data={record.statusBreakdown} />
        <Breakdown title="Record Types" data={record.typeBreakdown} />
        <Breakdown title="Record Volume" data={record.volumeByCurrency} currency />
      </div>
      <div className="table-wrap">
        <table>
          <thead><tr><th>Code</th><th>Time</th><th>Type</th><th>Provider</th><th>Amount</th><th>Status</th><th>Route</th></tr></thead>
          <tbody>
            {(record.transactions || []).map((item) => (
              <tr key={item.transactionId}>
                <td><strong>{item.transactionCode || `#${item.transactionId}`}</strong><span>{item.externalId || 'No external id'}</span></td>
                <td>{shortDate(item.timestamp)}</td>
                <td>{item.type}</td>
                <td>{item.provider}</td>
                <td>{money(item.amount, item.currency)}</td>
                <td><Badge status={item.status} /></td>
                <td><span>{item.sourceRail || 'SOURCE'}</span><span>{item.destinationRail || item.routeGroup || 'DESTINATION'}</span></td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
}

function MerchantTable({ items, selectedId, onSelect, onApprove, onSuspend }) {
  return (
    <div className="table-wrap">
      <table>
        <thead><tr><th>Business</th><th>Mode</th><th>API keys</th><th>Settlement</th><th>Webhook</th><th>Created</th><th>Actions</th></tr></thead>
        <tbody>
          {items.map((item) => {
            const mode = item.status === 'SANDBOX' ? 'Sandbox' : item.status === 'ACTIVE' ? 'Live' : item.status;
            return (
              <tr key={item.id} className={selectedId === item.id ? 'selected' : ''}>
                <td><strong>{item.businessName || 'Sandbox Workspace'}</strong><span>{item.businessEmail || `User #${item.userId}`}</span></td>
                <td><Badge status={mode} /><span>KYC: {item.kycStatus || 'NONE'}</span></td>
                <td><span>{item.publicKey || 'No public key'}</span><span>{item.publicKey?.startsWith('npy_test_') ? 'Test credentials' : 'Production credentials'}</span></td>
                <td><strong>{money(item.pendingSettlement || 0, item.settlementCurrency || 'KSH')}</strong><span>{item.settlementPhone || item.settlementBankName || 'No destination'}</span></td>
                <td><span>{item.webhookUrl || 'No webhook URL'}</span></td>
                <td>{shortDate(item.createdAt)}</td>
                <td className="row-actions">
                  <button type="button" onClick={() => onSelect(item)}>Review</button>
                  <button type="button" onClick={() => onApprove(item)}>Approve</button>
                  <button type="button" onClick={() => onSuspend(item)}>Suspend</button>
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}

function WebhookTable({ items, onRetry }) {
  return (
    <div className="table-wrap">
      <table>
        <thead><tr><th>Event</th><th>Merchant</th><th>Status</th><th>Attempts</th><th>HTTP</th><th>Next retry</th><th></th></tr></thead>
        <tbody>
          {items.map((item) => (
            <tr key={item.id}>
              <td><strong>{item.eventType}</strong><span>{item.eventId}</span></td>
              <td>#{item.merchantId}</td>
              <td><Badge status={item.status} /></td>
              <td>{item.attempts}</td>
              <td>{item.lastHttpStatus || 'n/a'}<span>{item.lastError}</span></td>
              <td>{shortDate(item.nextRetryAt)}</td>
              <td><button type="button" onClick={() => onRetry(item.id)}>Retry</button></td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function CaseTable({ title, items, columns }) {
  return <Panel title={title} subtitle="Tracked operational and legal work queue"><div className="table-wrap"><table><thead><tr>{columns.map((column) => <th key={column}>{column.replace(/([A-Z])/g, ' $1')}</th>)}</tr></thead><tbody>{items.map((item) => <tr key={item.id}>{columns.map((column) => <td key={column}>{column === 'status' ? <Badge status={item[column]} /> : item[column]}</td>)}</tr>)}</tbody></table></div></Panel>;
}

function Checklist({ items }) {
  return <div className="checklist">{items.map((item) => <label key={item}><input type="checkbox" /> <span>{item}</span></label>)}</div>;
}

function Info({ label, value }) {
  return <div className="info-item"><span>{label}</span><strong>{value}</strong></div>;
}

export default App;
