import { useState, useEffect } from 'react';
import { AuthContext } from './authContextValue';

const API = import.meta.env.VITE_API_BASE_URL || 'https://nyle-pay.onrender.com';
const SESSION_KEY = 'npy_business_session';
const LEGACY_SESSION_KEY = 'npy_business_session';
const IDLE_TIMEOUT_MS = 30 * 60 * 1000;

function now() {
  return Date.now();
}

function readSession() {
  const stored = sessionStorage.getItem(SESSION_KEY);
  if (stored) return stored;

  const legacy = localStorage.getItem(LEGACY_SESSION_KEY);
  if (legacy) {
    localStorage.removeItem(LEGACY_SESSION_KEY);
  }
  return legacy;
}

function writeSession(session) {
  sessionStorage.setItem(
    SESSION_KEY,
    JSON.stringify({
      ...session,
      lastSeenAt: now(),
    }),
  );
}

function clearStoredSession() {
  sessionStorage.removeItem(SESSION_KEY);
  localStorage.removeItem(LEGACY_SESSION_KEY);
}

function isSessionIdle(session) {
  const lastSeenAt = Number(session?.lastSeenAt || 0);
  return !lastSeenAt || now() - lastSeenAt > IDLE_TIMEOUT_MS;
}

function normalizeSession(data) {
  return {
    token: data.token,
    userId: data.userId,
    email: data.email,
    fullName: data.fullName,
    accountNumber: data.accountNumber,
    emailVerified: data.emailVerified,
    businessId: data.businessId || null,
    businessName: data.businessName || null,
    apiKeys: data.apiKeys || null,
  };
}

export function AuthProvider({ children }) {
  const [user, setUser]     = useState(null);
  const [loading, setLoading] = useState(true);

  useEffect(() => {
    let cancelled = false;

    const clearSession = () => {
      clearStoredSession();
      if (!cancelled) setUser(null);
    };

    const validateStoredSession = async () => {
      const stored = readSession();
      if (!stored) {
        if (!cancelled) setLoading(false);
        return;
      }

      let session;
      try {
        session = JSON.parse(stored);
        if (!session.lastSeenAt) {
          session.lastSeenAt = now();
        }
      } catch {
        clearSession();
        if (!cancelled) setLoading(false);
        return;
      }

      if (!session?.token || isSessionIdle(session)) {
        clearSession();
        if (!cancelled) setLoading(false);
        return;
      }

      try {
        const res = await fetch(`${API}/api/business/me`, {
          headers: { Authorization: `Bearer ${session.token}` },
        });
        const json = await res.json();
        if (!res.ok || !json.success) {
          throw new Error(json.message || 'Session expired');
        }
        const validated = normalizeSession({ ...json.data, token: session.token });
        writeSession(validated);
        if (!cancelled) setUser(validated);
      } catch {
        clearSession();
      } finally {
        if (!cancelled) setLoading(false);
      }
    };

    validateStoredSession();

    return () => {
      cancelled = true;
    };
  }, []);

  useEffect(() => {
    if (!user?.token) return undefined;

    const refreshActivity = () => {
      writeSession(user);
    };
    const enforceIdleTimeout = () => {
      const stored = readSession();
      if (!stored) return;
      try {
        if (isSessionIdle(JSON.parse(stored))) {
          clearStoredSession();
          setUser(null);
        }
      } catch {
        clearStoredSession();
        setUser(null);
      }
    };

    const events = ['click', 'keydown', 'pointerdown', 'visibilitychange'];
    events.forEach((event) => window.addEventListener(event, refreshActivity));
    const timer = window.setInterval(enforceIdleTimeout, 60 * 1000);

    return () => {
      events.forEach((event) => window.removeEventListener(event, refreshActivity));
      window.clearInterval(timer);
    };
  }, [user]);

  const storeSession = (data) => {
    const session = normalizeSession(data);
    writeSession(session);
    setUser(session);
    return session;
  };

  /**
   * Sign in with email + password against the real NylePay backend.
   * On success stores the JWT and user profile for the current browser tab only.
   */
  const login = async (email, password) => {
    const res = await fetch(`${API}/api/auth/login`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ email, password }),
    });
    const json = await res.json();
    if (!res.ok || !json.success) {
      throw new Error(json.message || 'Invalid credentials');
    }
    return storeSession(json.data);
  };

  const requestBusinessAccess = async ({ fullName, email, password, mode }) => {
    const res = await fetch(`${API}/api/auth/business-access/request`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ fullName, email, password, mode }),
    });
    const json = await res.json();
    if (!res.ok || !json.success) {
      throw new Error(json.message || 'Unable to send confirmation email');
    }
    return json.data;
  };

  const requestPasswordReset = async (email) => {
    const res = await fetch(`${API}/api/auth/forgot-password?email=${encodeURIComponent(email)}`, {
      method: 'POST',
    });
    const json = await res.json();
    if (!res.ok || !json.success) {
      throw new Error(json.message || 'Unable to send password reset email');
    }
    return json;
  };

  const resetPassword = async ({ token, password }) => {
    const params = new URLSearchParams({ token, newPassword: password });
    const res = await fetch(`${API}/api/auth/reset-password?${params.toString()}`, {
      method: 'POST',
    });
    const json = await res.json();
    if (!res.ok || !json.success) {
      throw new Error(json.message || 'Unable to reset password');
    }
    return json;
  };

  const confirmBusinessAccess = async ({ email, code }) => {
    const res = await fetch(`${API}/api/auth/business-access/confirm`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ email, code }),
    });
    const json = await res.json();
    if (!res.ok || !json.success) {
      throw new Error(json.message || 'Email confirmation failed');
    }
    return storeSession(json.data);
  };

  /**
   * Create a new NylePay user account required before business onboarding.
   * mpesaNumber and countryCode are required by the backend.
   */
  const signup = async (email, password, fullName, mpesaNumber = '', countryCode = 'KE') => {
    const res = await fetch(`${API}/api/auth/register`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ email, password, fullName, mpesaNumber, countryCode }),
    });
    const json = await res.json();
    if (!res.ok || !json.success) {
      throw new Error(json.message || 'Registration failed');
    }
    // Auto-login after successful registration
    return login(email, password);
  };

  const updateBusinessInfo = (info) => {
    const updated = { ...user, ...info };
    writeSession(updated);
    setUser(updated);
  };

  const logout = () => {
    clearStoredSession();
    setUser(null);
  };

  return (
    <AuthContext.Provider value={{ user, loading, login, signup, requestBusinessAccess, confirmBusinessAccess, requestPasswordReset, resetPassword, logout, updateBusinessInfo }}>
      {children}
    </AuthContext.Provider>
  );
}
