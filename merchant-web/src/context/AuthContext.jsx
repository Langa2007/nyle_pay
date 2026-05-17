import React, { useState, useEffect } from 'react';
import { AuthContext } from './authContextValue';

const API = import.meta.env.VITE_API_BASE_URL || 'https://nyle-pay.onrender.com';

export function AuthProvider({ children }) {
  const [user, setUser]     = useState(null);
  const [loading, setLoading] = useState(true);

  useEffect(() => {
    let cancelled = false;

    const clearSession = () => {
      localStorage.removeItem('npy_business_session');
      if (!cancelled) setUser(null);
    };

    const validateStoredSession = async () => {
      const stored = localStorage.getItem('npy_business_session');
      if (!stored) {
        if (!cancelled) setLoading(false);
        return;
      }

      let session;
      try {
        session = JSON.parse(stored);
      } catch {
        clearSession();
        if (!cancelled) setLoading(false);
        return;
      }

      if (!session?.token) {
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
        localStorage.setItem('npy_business_session', JSON.stringify(validated));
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

  const normalizeSession = (data) => ({
    token: data.token,
    userId: data.userId,
    email: data.email,
    fullName: data.fullName,
    accountNumber: data.accountNumber,
    emailVerified: data.emailVerified,
    businessId: data.businessId || null,
    businessName: data.businessName || null,
    apiKeys: data.apiKeys || null,
  });

  const storeSession = (data) => {
    const session = normalizeSession(data);
    localStorage.setItem('npy_business_session', JSON.stringify(session));
    setUser(session);
    return session;
  };

  /**
   * Sign in with email + password against the real NylePay backend.
   * On success stores the JWT and user profile in localStorage.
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
    localStorage.setItem('npy_business_session', JSON.stringify(updated));
    setUser(updated);
  };

  const logout = () => {
    localStorage.removeItem('npy_business_session');
    setUser(null);
  };

  return (
    <AuthContext.Provider value={{ user, loading, login, signup, requestBusinessAccess, confirmBusinessAccess, requestPasswordReset, resetPassword, logout, updateBusinessInfo }}>
      {children}
    </AuthContext.Provider>
  );
}
