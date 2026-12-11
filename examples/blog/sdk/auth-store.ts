import { create } from 'zustand';
import { persist } from 'zustand/middleware';
import type * as Types from './types';

interface AuthState {
  token: string | null;
  refreshToken: string | null;
  user: Types.User | null;
  setAuth: (token: string, user: Types.User, refreshToken?: string) => void;
  clearAuth: () => void;
  isAuthenticated: () => boolean;
}

export const useAuthStore = create<AuthState>()(
  persist(
    (set, get) => ({
      token: null,
      refreshToken: null,
      user: null,
      setAuth: (token, user, refreshToken = null) =>
        set({
          token,
          user,
          refreshToken,
        }),
      clearAuth: () =>
        set({
          token: null,
          refreshToken: null,
          user: null,
        }),
      isAuthenticated: () => !!get().token,
    }),
    {
      name: 'auth-storage',
    }
  )
);

/**
 * A header session belongs to one browser tab: an operation with
 * credential: "header" returns its opaque id instead of setting the session
 * cookie. The id lives in this tab's sessionStorage, every request of the SDK
 * sends it as the X-Auth-Session header, and the server reads it before the
 * cookie, so the cookie session the browser's other tabs share goes on
 * untouched. A WebSocket of this tab buys a single-use ticket with it
 * (webSocketUrlWithTicket in ./websocket): the id never goes into a URL.
 */
export const AUTH_SESSION_HEADER = 'X-Auth-Session';
const AUTH_SESSION_STORAGE_KEY = 'ang.authSession';

export const getHeaderAuthSession = (): string | null => {
  try {
    if (typeof window === 'undefined' || !window.sessionStorage) return null;
    const value = window.sessionStorage.getItem(AUTH_SESSION_STORAGE_KEY);
    return value && value.trim() ? value.trim() : null;
  } catch {
    return null;
  }
};

export const setHeaderAuthSession = (sessionId: string | null) => {
  try {
    if (typeof window === 'undefined' || !window.sessionStorage) return;
    if (sessionId && sessionId.trim()) window.sessionStorage.setItem(AUTH_SESSION_STORAGE_KEY, sessionId.trim());
    else window.sessionStorage.removeItem(AUTH_SESSION_STORAGE_KEY);
  } catch {
    // storage unavailable: the tab simply has no header session
  }
};
