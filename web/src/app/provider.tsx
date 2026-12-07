import { QueryClientProvider } from '@tanstack/react-query'
import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import {
  ApiClient,
  consumeAuthLink,
  fetchAuthSession,
  fetchUserActorIds,
  isActorRejected,
  isUnauthorized,
  loginLocalSession,
  logoutWebSession,
  upgradeLegacyTokenSession,
} from '@/api/client'
import { queryKeysForEvent, subscribeEventStream } from '@/api/events'
import type { AuthSession } from '@/api/types'
import { LEGACY_ACTOR, resolveActor } from '@/lib/actors'
import { AppStorage, browserStore } from '@/lib/storage'
import { connection } from './connection'
import { createQueryClient, invalidateOnReconnect, LOGIN_ACTORS_KEY, refreshForActor } from './query-client'
import { ApiContext, AppStateContext, BASE_URL, CLIENT_HOST, type AppState, type AuthStatus } from './state'

const storage = new AppStorage(browserStore())
const LINK_CONSUME_FAILED_NOTICE = '1회용 로그인 링크가 만료되었거나 이미 사용되었습니다.'

interface BootstrapResult {
  session: AuthSession | null
  authenticated: boolean
  notice: string | null
}

function takeLoginCodeFromLocation(): string | null {
  if (typeof window === 'undefined') return null
  const params = new URLSearchParams(window.location.search)
  const raw = params.get('login')
  if (raw === null) return null
  const url = new URL(window.location.href)
  url.searchParams.delete('login')
  const nextUrl = `${url.pathname}${url.search}${url.hash}`
  window.history.replaceState(window.history.state, '', nextUrl)
  const trimmed = raw.trim()
  return trimmed || null
}

async function bootstrapAuthSession(sessionId: string): Promise<BootstrapResult> {
  const loginCode = takeLoginCodeFromLocation()
  if (loginCode) {
    try {
      const res = await consumeAuthLink(BASE_URL, CLIENT_HOST, loginCode)
      if (res.authenticated && res.actor) {
        return { session: res, authenticated: true, notice: null }
      }
      return { session: res, authenticated: false, notice: LINK_CONSUME_FAILED_NOTICE }
    } catch {
      const fallback = await fetchAuthSession(BASE_URL).catch(() => null)
      return { session: fallback, authenticated: false, notice: LINK_CONSUME_FAILED_NOTICE }
    } finally {
      storage.clearToken()
    }
  }

  let res: AuthSession
  try {
    res = await fetchAuthSession(BASE_URL)
  } catch {
    return { session: null, authenticated: false, notice: null }
  }

  if (res.authenticated && res.actor) {
    storage.clearToken()
    return { session: res, authenticated: true, notice: null }
  }

  if (!res.authenticated && res.local_mode) {
    try {
      const localRes = await loginLocalSession(BASE_URL, CLIENT_HOST)
      if (localRes.authenticated && localRes.actor) {
        storage.clearToken()
        return { session: localRes, authenticated: true, notice: null }
      }
      return { session: localRes, authenticated: false, notice: null }
    } catch {
      return { session: res, authenticated: false, notice: null }
    }
  }

  const legacyToken = storage.getToken()
  if (legacyToken) {
    try {
      let legacyActor = storage.getActor()
      if (!legacyActor) {
        const users = await fetchUserActorIds({
          baseUrl: BASE_URL,
          token: legacyToken,
          sessionId,
          clientHost: CLIENT_HOST,
        })
        const resolution = resolveActor(users, [LEGACY_ACTOR])
        if (resolution.kind === 'use') {
          legacyActor = resolution.actor
        } else if (resolution.kind === 'choose') {
          legacyActor = resolution.users[0] ?? null
        }
      }
      if (legacyActor) {
        const upgraded = await upgradeLegacyTokenSession({
          baseUrl: BASE_URL,
          token: legacyToken,
          actor: legacyActor,
          sessionId,
          clientHost: CLIENT_HOST,
        })
        if (upgraded.authenticated && upgraded.actor) {
          return { session: upgraded, authenticated: true, notice: null }
        }
      }
    } catch {
      // 승격 실패 시 로그인 화면으로 내려간다.
    } finally {
      storage.clearToken()
    }
  }

  return { session: res, authenticated: false, notice: null }
}

export function AppStateProvider({ children }: { children: ReactNode }) {
  const [authStatus, setAuthStatus] = useState<AuthStatus>('checking')
  const [authSession, setAuthSession] = useState<AuthSession | null>(null)
  const [actor, setActor] = useState<string | null>(null)
  const [project, setProject] = useState<string | null>(() => storage.getProject())
  const [authNotice, setAuthNotice] = useState<string | null>(null)
  const sessionId = useMemo(() => storage.getSessionId(), [])
  const bootstrapRef = useRef<Promise<BootstrapResult> | null>(null)

  const applyAuthSession = useCallback((session: AuthSession) => {
    setAuthSession(session)
    if (session.authenticated && session.actor) {
      storage.clearToken()
      storage.setActor(session.actor)
      setActor(session.actor)
      setAuthStatus('authenticated')
      setAuthNotice(null)
      connection.reset()
    } else {
      storage.clearActor()
      setActor(null)
      setAuthStatus('unauthenticated')
    }
  }, [])

  const refreshAuthSession = useCallback(async () => {
    try {
      const session = await fetchAuthSession(BASE_URL)
      setAuthSession(session)
      if (session.authenticated && session.actor) {
        storage.clearToken()
        storage.setActor(session.actor)
        setActor(session.actor)
        setAuthStatus('authenticated')
      } else {
        storage.clearActor()
        setActor(null)
        setAuthStatus('unauthenticated')
      }
    } catch {
      setAuthStatus((prev) => (prev === 'checking' ? 'unauthenticated' : prev))
    }
  }, [])

  useEffect(() => {
    let cancelled = false
    if (!bootstrapRef.current) {
      bootstrapRef.current = bootstrapAuthSession(sessionId)
    }
    void bootstrapRef.current.then((outcome) => {
      if (cancelled) return
      if (outcome.authenticated && outcome.session) {
        applyAuthSession(outcome.session)
        return
      }
      setAuthSession(outcome.session)
      setActor(null)
      setAuthStatus('unauthenticated')
      if (outcome.notice) {
        setAuthNotice(outcome.notice)
      }
    })
    return () => {
      cancelled = true
    }
  }, [applyAuthSession, sessionId])

  const handleUnauthorized = useCallback(() => {
    storage.clearToken()
    setAuthStatus('unauthenticated')
    setActor(null)
    setAuthNotice('세션이 만료되었습니다. 다시 로그인해 주세요.')
    void fetchAuthSession(BASE_URL)
      .then((session) => setAuthSession(session))
      .catch(() => {})
  }, [])

  // 서버가 행위자를 거절하면 query-client가 저장값을 지운 뒤 부른다.
  const handleActorCleared = useCallback(() => setActor(null), [])

  const [queryClient] = useState(() =>
    createQueryClient({ storage, onUnauthorized: handleUnauthorized, onActorCleared: handleActorCleared }),
  )

  // 행위자가 바뀌면 이전 행위자로 받은 캐시를 다시 받는다. 클라이언트가 새 행위자로 바뀐 뒤에 실행된다.
  useEffect(() => {
    refreshForActor(queryClient, actor)
  }, [actor, queryClient])

  const login = useCallback(
    (value: string, picked: string) => {
      const trimmed = value.trim()
      storage.clearToken()
      if (!trimmed) return
      void upgradeLegacyTokenSession({
        baseUrl: BASE_URL,
        token: trimmed,
        actor: picked,
        sessionId,
        clientHost: CLIENT_HOST,
      })
        .then((session) => applyAuthSession(session))
        .catch(() => {
          setAuthNotice('세션 로그인에 실패했습니다. 다시 시도해 주세요.')
        })
    },
    [applyAuthSession, sessionId],
  )

  const logout = useCallback(() => {
    storage.clearToken()
    storage.clearActor()
    setAuthStatus('unauthenticated')
    setActor(null)
    setAuthNotice(null)
    connection.reset()
    queryClient.clear()
    void logoutWebSession(BASE_URL, CLIENT_HOST)
      .catch(() => {})
      .then(() => fetchAuthSession(BASE_URL))
      .then((session) => setAuthSession(session))
      .catch(() => {})
  }, [queryClient])

  const selectActor = useCallback((picked: string) => {
    storage.setActor(picked)
    setActor(picked)
    connection.reset()
  }, [])

  const selectProject = useCallback((key: string | null) => {
    storage.setProject(key)
    setProject(key)
  }, [])

  const client = useMemo(
    () =>
      authStatus === 'authenticated' && actor
        ? new ApiClient({ baseUrl: BASE_URL, actor, sessionId, clientHost: CLIENT_HOST })
        : null,
    [authStatus, actor, sessionId],
  )

  useEffect(() => {
    if (!client) return
    const controller = new AbortController()
    connection.markStreamConnecting()
    void subscribeEventStream(
      client,
      {
        onOpen: ({ reconnected, hadCursor }) => {
          connection.markStreamConnected()
          if (reconnected && !hadCursor) {
            invalidateOnReconnect(queryClient)
          }
        },
        onHeartbeat: () => {
          connection.markOk()
        },
        onEvent: (ev) => {
          connection.markOk()
          const seen = new Set<string>()
          for (const queryKey of queryKeysForEvent(ev)) {
            const serialized = JSON.stringify(queryKey)
            if (seen.has(serialized)) continue
            seen.add(serialized)
            void queryClient.invalidateQueries({ queryKey })
          }
        },
        onAuthError: (err) => {
          if (isUnauthorized(err)) {
            handleUnauthorized()
          } else if (isActorRejected(err)) {
            queryClient.removeQueries({ queryKey: LOGIN_ACTORS_KEY, type: 'inactive' })
            storage.clearActor()
            handleActorCleared()
          }
        },
        onDisconnect: (err) => {
          connection.markStreamReconnecting(err)
        },
      },
      { signal: controller.signal },
    ).catch(() => {})
    return () => controller.abort()
  }, [client, queryClient, handleUnauthorized, handleActorCleared])

  const state = useMemo<AppState>(
    () => ({
      token: null,
      actor,
      project,
      sessionId,
      authNotice,
      authStatus,
      authSession,
      login,
      logout,
      selectActor,
      selectProject,
      applyAuthSession,
      refreshAuthSession,
    }),
    [
      actor,
      project,
      sessionId,
      authNotice,
      authStatus,
      authSession,
      login,
      logout,
      selectActor,
      selectProject,
      applyAuthSession,
      refreshAuthSession,
    ],
  )

  return (
    <QueryClientProvider client={queryClient}>
      <AppStateContext.Provider value={state}>
        <ApiContext.Provider value={client}>{children}</ApiContext.Provider>
      </AppStateContext.Provider>
    </QueryClientProvider>
  )
}
