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

function writeSession(session, lastSeenAt = now()) {
  sessionStorage.setItem(
    SESSION_KEY,
    JSON.stringify({
      ...session,
      lastSeenAt,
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
    token: data.token || data.accessToken,
    refreshToken: data.refreshToken || '',
    expiresIn: Number(data.expiresIn || 900),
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

async function refreshAccessToken(session) {
  if (!session?.refreshToken) throw new Error('Session expired. Please sign in again.');
  const res = await fetch(`${API}/api/auth/refresh-token`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ refreshToken: session.refreshToken }),
  });
  const json = await res.json();
  if (!res.ok || !json.success) {
    throw new Error(json.message || 'Session expired');
  }
  return {
    ...session,
    token: json.data.accessToken || json.data.token,
    refreshToken: json.data.refreshToken,
    expiresIn: Number(json.data.expiresIn || 900),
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

      if (!session?.token || !session?.refreshToken || isSessionIdle(session)) {
        clearSession();
        if (!cancelled) setLoading(false);
        return;
      }

      try {
        let activeSession = session;
        let res = await fetch(`${API}/api/business/me`, {
          headers: { Authorization: `Bearer ${activeSession.token}` },
        });
        if (res.status === 401) {
          activeSession = await refreshAccessToken(activeSession);
          res = await fetch(`${API}/api/business/me`, {
            headers: { Authorization: `Bearer ${activeSession.token}` },
          });
        }
        const json = await res.json();
        if (!res.ok || !json.success) {
          throw new Error(json.message || 'Session expired');
        }
        const validated = normalizeSession({
          ...json.data,
          token: activeSession.token,
          refreshToken: activeSession.refreshToken,
          expiresIn: activeSession.expiresIn,
        });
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

    let refreshing = false;
    const refreshServerSession = async () => {
      if (refreshing) return;
      refreshing = true;
      try {
        const stored = readSession();
        if (!stored) return;
        const session = JSON.parse(stored);
        if (isSessionIdle(session)) {
          clearStoredSession();
          setUser(null);
          return;
        }
        const refreshed = await refreshAccessToken(session);
        writeSession(refreshed, session.lastSeenAt);
        setUser(refreshed);
      } catch (error) {
        console.error('Merchant session refresh failed:', error);
        clearStoredSession();
        setUser(null);
      } finally {
        refreshing = false;
      }
    };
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
    const refreshTimer = window.setInterval(
      refreshServerSession,
      Math.max(30 * 1000, Math.min(5 * 60 * 1000, user.expiresIn * 500)),
    );

    return () => {
      events.forEach((event) => window.removeEventListener(event, refreshActivity));
      window.clearInterval(timer);
      window.clearInterval(refreshTimer);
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
    const res = await fetch(`${API}/api/auth/forgot-password`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ email }),
    });
    const json = await res.json();
    if (!res.ok || !json.success) {
      throw new Error(json.message || 'Unable to send password reset email');
    }
    return json;
  };

  const resetPassword = async ({ token, password }) => {
    const res = await fetch(`${API}/api/auth/reset-password`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ token, newPassword: password }),
    });
    const json = await res.json();
    if (!res.ok || !json.success) {
      throw new Error(json.message || 'Unable to reset password');
    }
    return json;
  };

  const requestStepUpOTP = async (purpose) => {
    if (!user?.userId || !user?.token) throw new Error('Sign in before requesting a verification code.');
    const query = new URLSearchParams({ userId: user.userId, purpose });
    const res = await fetch(`${API}/api/auth/otp/request?${query}`, {
      method: 'POST',
      headers: { Authorization: `Bearer ${user.token}` },
    });
    const json = await res.json();
    if (!res.ok || !json.success) {
      throw new Error(json.message || 'Unable to send verification code');
    }
    return json.data;
  };

  const verifyStepUpOTP = async (purpose, otp) => {
    if (!user?.userId || !user?.token) throw new Error('Sign in before verifying a code.');
    const query = new URLSearchParams({ userId: user.userId, purpose });
    const res = await fetch(`${API}/api/auth/otp/verify?${query}`, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        Authorization: `Bearer ${user.token}`,
      },
      body: JSON.stringify({ otp }),
    });
    const json = await res.json();
    if (!res.ok || !json.success) {
      throw new Error(json.message || 'Verification code is invalid or expired');
    }
    return json.data;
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

  const logout = async () => {
    try {
      if (user?.refreshToken) {
        const res = await fetch(`${API}/api/auth/logout`, {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ refreshToken: user.refreshToken }),
        });
        if (!res.ok) throw new Error(`Logout failed with status ${res.status}`);
      }
    } catch (error) {
      console.error('Server-side logout failed:', error);
    } finally {
      clearStoredSession();
      setUser(null);
    }
  };

  return (
    <AuthContext.Provider value={{ user, loading, login, signup, requestBusinessAccess, confirmBusinessAccess, requestPasswordReset, resetPassword, requestStepUpOTP, verifyStepUpOTP, logout, updateBusinessInfo }}>
      {children}
    </AuthContext.Provider>
  );
}
