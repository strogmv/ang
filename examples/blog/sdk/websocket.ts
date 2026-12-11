// This file is auto-generated. Do not edit.
import { AUTH_SESSION_HEADER, getHeaderAuthSession, useAuthStore } from './auth-store';
import type * as Types from './types';

export type EventMap = {
  CommentCreated: Types.CommentCreated;
  PostCreated: Types.PostCreated;
  PostPublished: Types.PostPublished;
  PostUpdated: Types.PostUpdated;
  UserLoggedIn: Types.UserLoggedIn;
  UserRegistered: Types.UserRegistered;
};

export type WSMessage = {
  [K in keyof EventMap]: { type: K; payload: EventMap[K] }
}[keyof EventMap];

export type ConnectState = 'connecting' | 'connected' | 'reconnecting' | 'disconnected';

export type WebSocketClientOptions = {
  handleNetworkEvents?: boolean;
  reconnectBaseDelayMs?: number;
  maxReconnectDelayMs?: number;
  heartbeatIntervalMs?: number;
  heartbeatTimeoutMs?: number;
  maxQueuedMessages?: number;
};

type Listener<T> = (data: T) => void;
type StateListener = (state: ConnectState) => void;
type InternalWSMessage = { type: 'pong'; payload?: { ts?: string | number } };

export interface WebSocketLogger {
  info?: (message: string, meta?: unknown) => void;
  warn?: (message: string, meta?: unknown) => void;
  error?: (message: string, meta?: unknown) => void;
}

const noopWebSocketLogger: Required<WebSocketLogger> = {
  info: () => undefined,
  warn: () => undefined,
  error: () => undefined,
};

// Vite replaces `import.meta.env` at build time only where the expression is
// written out as it is. Reading it through a variable (`const m = import.meta;
// m.env`) survives into the bundle untouched, finds nothing at runtime, and
// the socket falls back to ws://localhost:8080 — which is how every chat,
// presence and notification socket in production ended up dialling the
// visitor's own machine while the REST client, written the direct way, worked.
export const getWebSocketBaseUrl = (): string => {
  try {
    const viteBase = (import.meta.env as { VITE_API_URL?: string } | undefined)?.VITE_API_URL;
    if (typeof viteBase === 'string' && viteBase.trim() !== '') {
      return viteBase.replace(/^http/, 'ws');
    }
  } catch {
    // ignore env probing failures outside Vite
  }
  return 'http://localhost:8080'.replace(/^http/, 'ws');
};

let wsLogger: Required<WebSocketLogger> = noopWebSocketLogger;

export const setWebSocketLogger = (logger: WebSocketLogger) => {
  wsLogger = {
    info: logger.info ?? noopWebSocketLogger.info,
    warn: logger.warn ?? noopWebSocketLogger.warn,
    error: logger.error ?? noopWebSocketLogger.error,
  };
};

/** Close code the server uses when the socket's session ended (idle, expired, signed out elsewhere). */
export const WS_SESSION_ENDED_CLOSE_CODE = 4401;

/** Close code of a live room whose viewer lost access to it (application withdrawn or rejected). */
export const WS_ACCESS_REVOKED_CLOSE_CODE = 4403;

let sessionEndedListener: (() => void) | null = null;

/**
 * A browser sends only cookies on a WebSocket handshake. A tab whose session is
 * a header session (X-Auth-Session) first buys a ticket for it here: a random
 * value that opens one socket of that session within half a minute. The
 * session id itself never goes into a URL. Without a header session the
 * socket rides the session cookie and needs no ticket.
 */
export const WS_TICKET_PATH = '';

/** The session a ticket was asked for has ended: the socket must not reconnect. */
export class WebSocketSessionEndedError extends Error {}

/** The socket URL this tab dials: with a fresh ticket when its session is a header session. */
export const webSocketUrlWithTicket = async (url: string): Promise<string> => {
  const sessionId = getHeaderAuthSession();
  if (!sessionId) {
    return url;
  }
  if (!WS_TICKET_PATH) {
    throw new Error('WebSocket: a header session needs a ticket route (auth.jwt.ws_ticket_path)');
  }
  const target = new URL(url, typeof window !== 'undefined' ? window.location.href : undefined);
  const secure = target.protocol === 'wss:' || target.protocol === 'https:';
  const response = await fetch(`${secure ? 'https:' : 'http:'}//${target.host}${WS_TICKET_PATH}`, {
    method: 'POST',
    credentials: 'include',
    headers: { [AUTH_SESSION_HEADER]: sessionId, 'Content-Type': 'application/json' },
    body: '{}',
  });
  if (response.status === 401) {
    throw new WebSocketSessionEndedError('WebSocket: the session ended');
  }
  if (!response.ok) {
    throw new Error(`WebSocket ticket: HTTP ${response.status}`);
  }
  const { ticket } = (await response.json()) as { ticket?: string };
  if (!ticket) {
    throw new Error('WebSocket ticket: empty answer');
  }
  target.searchParams.set('ws_ticket', ticket);
  return target.toString();
};

/**
 * Called once per socket the server closed because its session ended. Such a
 * socket does not reconnect: without a session it would only be refused again.
 */
export const setWebSocketSessionEndedListener = (listener: (() => void) | null) => {
  sessionEndedListener = listener;
};

export class WebSocketClient<T = WSMessage> {
  private ws: WebSocket | null = null;
  private readonly url: string;
  private reconnectAttempts = 0;
  private listeners: Map<string, Set<Listener<any>>> = new Map();
  private anyListeners: Set<Listener<T>> = new Set();
  private stateListeners: Set<StateListener> = new Set();
  private shouldReconnect = true;
  private connectPromise: Promise<void> | null = null;
  private reconnectTimer: ReturnType<typeof setTimeout> | null = null;
  private heartbeatTimer: ReturnType<typeof setInterval> | null = null;
  private heartbeatTimeoutTimer: ReturnType<typeof setTimeout> | null = null;
  private pendingMessages: any[] = [];
  private subscribedRooms: Set<string> = new Set();
  private token: string | null = null;
  private state: ConnectState = 'disconnected';
  private browserHooksInstalled = false;
  private readonly options: Required<WebSocketClientOptions>;

  private readonly handleOnline = () => {
    if (!this.shouldReconnect) {
      return;
    }
    if (this.ws?.readyState === WebSocket.OPEN || this.ws?.readyState === WebSocket.CONNECTING) {
      return;
    }
    void this.connect().catch(() => {});
  };

  private readonly handleVisibilityChange = () => {
    if (typeof document === 'undefined' || document.visibilityState !== 'visible') {
      return;
    }
    this.resume();
  };

  // Back from the bfcache (iOS Safari restores the page instead of reloading it).
  private readonly handlePageShow = (event: PageTransitionEvent) => {
    if (event.persisted) {
      this.resume();
    }
  };

  /**
   * The tab is in front again. A phone that slept with the app in the background
   * often keeps a socket that still says OPEN but is dead: probe it at once
   * instead of waiting for the next heartbeat, and skip any pending backoff.
   */
  private resume() {
    if (!this.shouldReconnect) {
      return;
    }
    if (this.ws?.readyState === WebSocket.OPEN) {
      if (this.rawSend({ type: 'ping', ts: Date.now() })) {
        this.scheduleHeartbeatTimeout();
      }
      return;
    }
    if (this.ws?.readyState === WebSocket.CONNECTING) {
      return;
    }
    this.clearReconnectTimer();
    this.reconnectAttempts = 0;
    void this.connect().catch(() => {});
  }

  constructor(url: string, tokenOrOptions?: string | WebSocketClientOptions, options?: WebSocketClientOptions) {
    this.url = url;
    this.token = typeof tokenOrOptions === 'string' ? tokenOrOptions : null;
    const resolvedOptions = typeof tokenOrOptions === 'string' ? options : tokenOrOptions;
    this.options = {
      handleNetworkEvents: false,
      reconnectBaseDelayMs: 1000,
      maxReconnectDelayMs: 30000,
      heartbeatIntervalMs: 25000,
      heartbeatTimeoutMs: 10000,
      maxQueuedMessages: 100,
      ...(resolvedOptions || {}),
    };
    this.installBrowserHooks();
  }

  public getState(): ConnectState {
    return this.state;
  }

  public onStateChange(listener: StateListener): () => void {
    this.stateListeners.add(listener);
    listener(this.state);
    return () => {
      this.stateListeners.delete(listener);
    };
  }

  public setToken(token: string | null) {
    this.token = token;
    if (this.ws?.readyState === WebSocket.OPEN) {
      this.sendAuthFrame();
    }
  }

  public async connect() {
    this.installBrowserHooks();
    this.shouldReconnect = true;
    if (this.ws?.readyState === WebSocket.OPEN) {
      return;
    }
    if (this.connectPromise) {
      return this.connectPromise;
    }

    this.clearReconnectTimer();
    this.setState(this.reconnectAttempts > 0 || this.state === 'reconnecting' ? 'reconnecting' : 'connecting');

    this.connectPromise = (async () => {
      let url: string;
      try {
        url = await webSocketUrlWithTicket(this.url);
      } catch (error) {
        this.connectPromise = null;
        if (error instanceof WebSocketSessionEndedError) {
          this.shouldReconnect = false;
          this.setState('disconnected');
          try {
            sessionEndedListener?.();
          } catch (listenerError) {
            wsLogger.error('WS session-ended listener failed', listenerError);
          }
        } else if (this.shouldReconnect) {
          this.scheduleReconnect();
        }
        throw error;
      }
      if (!this.shouldReconnect) {
        // closed while the ticket was on its way
        this.connectPromise = null;
        return;
      }
      await new Promise<void>((resolve, reject) => {
        let opened = false;
        let settled = false;

        const rejectOnce = (error: unknown) => {
          if (settled) {
            return;
          }
          settled = true;
          this.connectPromise = null;
          reject(error instanceof Error ? error : new Error(String(error || 'WebSocket connection failed')));
        };

        const resolveOnce = () => {
          if (settled) {
            return;
          }
          settled = true;
          this.connectPromise = null;
          resolve();
        };

        this.ws = new WebSocket(url);

        this.ws.onopen = () => {
          opened = true;
          this.reconnectAttempts = 0;
          this.sendAuthFrame();
          this.flushSubscribedRooms();
          this.flushPendingMessages();
          this.startHeartbeat();
          this.setState('connected');
          wsLogger.info('WS Connected');
          resolveOnce();
        };

        this.ws.onmessage = (event) => {
          this.acknowledgeHeartbeat();
          try {
            const message = JSON.parse(event.data) as WSMessage | InternalWSMessage;
            if (message?.type === 'pong') {
              return;
            }
            const typed = message as WSMessage;
            this.anyListeners.forEach((listener) => listener(message as T));
            const bucket = this.listeners.get(String(typed?.type));
            if (bucket) {
              bucket.forEach((listener) => listener(typed));
            }
          } catch (e) {
            wsLogger.error('WS Parse error', e);
          }
        };

        this.ws.onclose = (event) => {
          this.stopHeartbeat();
          if (this.ws?.readyState === WebSocket.CLOSED || this.ws?.readyState === WebSocket.CLOSING) {
            this.ws = null;
          }
          this.connectPromise = null;
          if (!opened) {
            rejectOnce(new Error(`WebSocket closed before open (${event.code})`));
          }
          if (event.code === WS_SESSION_ENDED_CLOSE_CODE) {
            this.shouldReconnect = false;
            try {
              sessionEndedListener?.();
            } catch (listenerError) {
              wsLogger.error('WS session-ended listener failed', listenerError);
            }
          }
          if (this.shouldReconnect) {
            this.scheduleReconnect();
          } else {
            this.setState('disconnected');
          }
        };

        this.ws.onerror = (err) => {
          wsLogger.error('WS Error', err);
          if (!opened) {
            rejectOnce(new Error('WebSocket connection error'));
            try {
              this.ws?.close();
            } catch {}
          }
        };
      });
    })();

    return this.connectPromise;
  }

  public subscribe(listener: Listener<T>): () => void {
    this.anyListeners.add(listener);
    if (this.ws?.readyState !== WebSocket.OPEN) {
      void this.connect().catch(() => {});
    }
    return () => {
      this.anyListeners.delete(listener);
    };
  }

  public on<K extends keyof EventMap>(type: K, listener: Listener<{ type: K; payload: EventMap[K] }>): () => void {
    const key = String(type);
    let bucket = this.listeners.get(key);
    if (!bucket) {
      bucket = new Set();
      this.listeners.set(key, bucket);
    }
    bucket.add(listener as Listener<any>);
    if (this.ws?.readyState !== WebSocket.OPEN) {
      void this.connect().catch(() => {});
    }
    return () => {
      const current = this.listeners.get(key);
      if (!current) {
        return;
      }
      current.delete(listener as Listener<any>);
      if (current.size === 0) {
        this.listeners.delete(key);
      }
    };
  }

  public send(data: any) {
    if (this.rawSend(data)) {
      return;
    }
    if (this.pendingMessages.length >= this.options.maxQueuedMessages) {
      this.pendingMessages.shift();
    }
    this.pendingMessages.push(data);
    if (this.shouldReconnect && this.ws?.readyState !== WebSocket.CONNECTING) {
      void this.connect().catch(() => {});
    }
  }

  public subscribeRoom(room: string) {
    const normalized = String(room || '').trim();
    if (!normalized) {
      return;
    }
    this.subscribedRooms.add(normalized);
    if (this.ws?.readyState === WebSocket.OPEN) {
      this.rawSend({ type: 'subscribe', room: normalized });
      return;
    }
    if (this.shouldReconnect && this.ws?.readyState !== WebSocket.CONNECTING) {
      void this.connect().catch(() => {});
    }
  }

  public unsubscribeRoom(room: string) {
    const normalized = String(room || '').trim();
    if (!normalized) {
      return;
    }
    this.subscribedRooms.delete(normalized);
    if (this.ws?.readyState === WebSocket.OPEN) {
      this.rawSend({ type: 'unsubscribe', room: normalized });
    }
  }

  public setSubscribedRooms(rooms: readonly string[]) {
    const next = new Set(
      (rooms || [])
        .map((room) => String(room || '').trim())
        .filter((room) => room !== '')
    );
    for (const room of this.subscribedRooms) {
      if (!next.has(room)) {
        this.unsubscribeRoom(room);
      }
    }
    for (const room of next) {
      if (!this.subscribedRooms.has(room)) {
        this.subscribeRoom(room);
      }
    }
  }

  public close() {
    this.shouldReconnect = false;
    this.clearReconnectTimer();
    this.stopHeartbeat();
    this.connectPromise = null;
    this.ws?.close();
    this.ws = null;
    this.setState('disconnected');
    this.uninstallBrowserHooks();
  }

  private setState(next: ConnectState) {
    if (this.state === next) {
      return;
    }
    this.state = next;
    this.stateListeners.forEach((listener) => listener(next));
  }

  private getActiveToken(): string | null {
    return this.token || useAuthStore.getState().token || null;
  }

  private sendAuthFrame() {
    const activeToken = this.getActiveToken();
    if (!activeToken || this.ws?.readyState !== WebSocket.OPEN) {
      return;
    }
    this.rawSend({ type: 'auth', token: activeToken });
  }

  private rawSend(data: any): boolean {
    if (this.ws?.readyState !== WebSocket.OPEN) {
      return false;
    }
    this.ws.send(JSON.stringify(data));
    return true;
  }

  private flushPendingMessages() {
    if (this.ws?.readyState !== WebSocket.OPEN || this.pendingMessages.length === 0) {
      return;
    }
    const queued = [...this.pendingMessages];
    this.pendingMessages = [];
    for (const message of queued) {
      if (!this.rawSend(message)) {
        this.pendingMessages.unshift(message);
        break;
      }
    }
  }

  private flushSubscribedRooms() {
    if (this.ws?.readyState !== WebSocket.OPEN || this.subscribedRooms.size === 0) {
      return;
    }
    for (const room of this.subscribedRooms) {
      this.rawSend({ type: 'subscribe', room });
    }
  }

  private clearReconnectTimer() {
    if (this.reconnectTimer) {
      clearTimeout(this.reconnectTimer);
      this.reconnectTimer = null;
    }
  }

  private scheduleReconnect() {
    if (!this.shouldReconnect || this.reconnectTimer) {
      return;
    }
    this.setState('reconnecting');
    const delay = Math.min(this.options.reconnectBaseDelayMs * Math.pow(2, this.reconnectAttempts), this.options.maxReconnectDelayMs);
    wsLogger.info(`Reconnecting in ${delay}ms...`);
    this.reconnectTimer = setTimeout(() => {
      this.reconnectTimer = null;
      this.reconnectAttempts++;
      void this.connect().catch((error) => {
        wsLogger.warn('WS reconnect attempt failed', error);
      });
    }, delay);
  }

  private startHeartbeat() {
    if (this.ws?.readyState !== WebSocket.OPEN) {
      return;
    }
    this.stopHeartbeat();
    this.heartbeatTimer = setInterval(() => {
      if (this.ws?.readyState !== WebSocket.OPEN) {
        return;
      }
      if (!this.rawSend({ type: 'ping', ts: Date.now() })) {
        return;
      }
      this.scheduleHeartbeatTimeout();
    }, this.options.heartbeatIntervalMs);
  }

  private stopHeartbeat() {
    if (this.heartbeatTimer) {
      clearInterval(this.heartbeatTimer);
      this.heartbeatTimer = null;
    }
    if (this.heartbeatTimeoutTimer) {
      clearTimeout(this.heartbeatTimeoutTimer);
      this.heartbeatTimeoutTimer = null;
    }
  }

  private scheduleHeartbeatTimeout() {
    this.acknowledgeHeartbeat();
    this.heartbeatTimeoutTimer = setTimeout(() => {
      if (this.ws?.readyState === WebSocket.OPEN) {
        wsLogger.warn('WS heartbeat timeout, forcing reconnect');
        this.ws.close();
      }
    }, this.options.heartbeatTimeoutMs);
  }

  private acknowledgeHeartbeat() {
    if (this.heartbeatTimeoutTimer) {
      clearTimeout(this.heartbeatTimeoutTimer);
      this.heartbeatTimeoutTimer = null;
    }
  }

  private installBrowserHooks() {
    if (!this.options.handleNetworkEvents || this.browserHooksInstalled) {
      return;
    }
    if (typeof window === 'undefined' || typeof document === 'undefined') {
      return;
    }
    window.addEventListener('online', this.handleOnline);
    document.addEventListener('visibilitychange', this.handleVisibilityChange);
    window.addEventListener('pageshow', this.handlePageShow);
    this.browserHooksInstalled = true;
  }

  private uninstallBrowserHooks() {
    if (!this.browserHooksInstalled) {
      return;
    }
    if (typeof window !== 'undefined') {
      window.removeEventListener('online', this.handleOnline);
      window.removeEventListener('pageshow', this.handlePageShow);
    }
    if (typeof document !== 'undefined') {
      document.removeEventListener('visibilitychange', this.handleVisibilityChange);
    }
    this.browserHooksInstalled = false;
  }
}
