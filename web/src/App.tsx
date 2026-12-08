import { Loader2Icon } from 'lucide-react'
import type { CSSProperties } from 'react'
import { BrowserRouter, Navigate, Route, Routes, useLocation } from 'react-router'
import { Toaster } from 'sonner'
import { AppStateProvider } from '@/app/provider'
import { useAppState } from '@/app/state'
import { AppShell } from '@/components/layout/app-shell'
import { backgroundOf } from '@/lib/overlay'
import { ActivityPage } from '@/pages/activity-page'
import { ActorsPage } from '@/pages/actors-page'
import { BoardPage } from '@/pages/board-page'
import { CommitsPage } from '@/pages/commits-page'
import { ContextPage } from '@/pages/context-page'
import { DevicePage } from '@/pages/device-page'
import { DocumentPage } from '@/pages/document-page'
import { DocumentsPage } from '@/pages/documents-page'
import { EpicDetailPage } from '@/pages/epic-detail-page'
import { IssueDetailPage } from '@/pages/issue-detail-page'
import { IssuesPage } from '@/pages/issues-page'
import { LoginPage } from '@/pages/login-page'
import { MessagesPage } from '@/pages/messages-page'
import { OverviewPage } from '@/pages/overview-page'
import { ReviewPage } from '@/pages/review-page'
import { SessionsPage } from '@/pages/sessions-page'
import { SpecHistoryPage, SpecsPage } from '@/pages/specs-page'
import { StagesPage } from '@/pages/stages-page'
import { TokensPage } from '@/pages/tokens-page'

// sonner는 px로 고정한 크기를 레이어 밖 CSS로 넣는다. 루트 글꼴 크기를 따르도록 기본 px 값을 rem(÷16)으로 덮어쓴다.
// 클래스 끝의 !는 레이어 밖 CSS보다 우선하게 하려는 것이다.
const TOAST_STYLE = {
  '--width': '22.25rem',
  '--border-radius': '0.5rem',
  '--toast-icon-margin-start': '-0.1875rem',
  '--toast-icon-margin-end': '0.25rem',
  '--toast-svg-margin-start': '-0.0625rem',
} as CSSProperties

const TOAST_CLASS_NAMES = {
  toast: 'gap-1.5! p-4! text-[0.8125rem]!',
  icon: 'size-4! [&_svg]:size-5!',
  content: 'gap-0.5!',
  closeButton: 'size-5! [&_svg]:size-3!',
}

function Root() {
  const { token, actor, authStatus } = useAppState()
  const location = useLocation()
  if (authStatus === 'checking') {
    return (
      <div className="flex min-h-screen items-center justify-center bg-background p-6">
        <div className="flex items-center gap-2 text-xs text-muted-foreground" role="status" aria-live="polite">
          <Loader2Icon className="size-3.5 animate-spin" />
          <span>연결 확인 중</span>
        </div>
      </div>
    )
  }
  const isAuthenticated = authStatus !== undefined ? authStatus === 'authenticated' : Boolean(token)
  if (!isAuthenticated || !actor) return <LoginPage />
  // 이슈 주소이면 그 밑에 그릴 화면의 위치. 이슈를 열어도 아래 화면이 다시 만들어지지 않도록,
  // 오버레이가 없을 때도 같은 방식(location 지정)으로 그린다.
  const background = backgroundOf(location)
  return (
    <>
      <Routes location={background ?? location}>
        <Route element={<AppShell overlayOpen={background !== null} />}>
          <Route index element={<Navigate to="/overview" replace />} />
          <Route path="/overview" element={<OverviewPage />} />
          <Route path="/board" element={<BoardPage />} />
          <Route path="/issues" element={<IssuesPage />} />
          <Route path="/activity" element={<ActivityPage />} />
          <Route path="/milestones" element={<Navigate to="/stages" replace />} />
          <Route path="/sessions" element={<SessionsPage />} />
          <Route path="/messages" element={<MessagesPage />} />
          <Route path="/documents" element={<DocumentsPage />} />
          <Route path="/documents/:project/:name" element={<DocumentPage />} />
          <Route path="/context" element={<ContextPage />} />
          <Route path="/commits" element={<CommitsPage />} />
          <Route path="/review" element={<ReviewPage />} />
          <Route path="/stages" element={<StagesPage />} />
          <Route path="/epics/:key" element={<EpicDetailPage />} />
          <Route path="/specs" element={<SpecsPage />} />
          <Route path="/specs/:project/:slug" element={<SpecHistoryPage />} />
          <Route path="/device" element={<DevicePage />} />
          <Route path="/actors" element={<ActorsPage />} />
          <Route path="/tokens" element={<TokensPage />} />
          <Route path="*" element={<Navigate to="/overview" replace />} />
        </Route>
      </Routes>
      {background ? (
        <Routes>
          <Route path="/issues/:key" element={<IssueDetailPage />} />
        </Routes>
      ) : null}
    </>
  )
}

export default function App() {
  return (
    <AppStateProvider>
      <BrowserRouter>
        <Root />
      </BrowserRouter>
      <Toaster
        theme="dark"
        position="bottom-right"
        richColors
        closeButton
        offset="1.5rem"
        mobileOffset="1rem"
        style={TOAST_STYLE}
        toastOptions={{ classNames: TOAST_CLASS_NAMES }}
      />
    </AppStateProvider>
  )
}
