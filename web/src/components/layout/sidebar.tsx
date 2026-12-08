import {
  ActivityIcon,
  BookOpenIcon,
  ChevronsUpDownIcon,
  FileTextIcon,
  FolderIcon,
  GitCommitHorizontalIcon,
  GitPullRequestIcon,
  KanbanIcon,
  KeyRoundIcon,
  LayersIcon,
  LayoutDashboardIcon,
  ListIcon,
  LogOutIcon,
  MessageSquareIcon,
  PlusIcon,
  SearchIcon,
  SettingsIcon,
  TerminalIcon,
  Trash2Icon,
  UsersIcon,
} from 'lucide-react'
import { useState, type ComponentType, type SVGProps } from 'react'
import { Link, NavLink } from 'react-router'
import { useActors, useProjects } from '@/api/queries'
import type { Project } from '@/api/types'
import { useConnection } from '@/app/connection'
import { useAppState } from '@/app/state'
import { IssueCreateDialog } from '@/components/issue/issue-create-dialog'
import { ProjectDeleteDialog } from '@/components/project/project-delete-dialog'
import { ProjectDialog } from '@/components/project/project-dialog'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Kbd } from '@/components/ui/kbd'
import { canSwitchActor, userActorIds } from '@/lib/actors'
import { PROJECT_STATUS_LABEL } from '@/lib/labels'
import { MENU_SHORTCUTS } from '@/lib/shortcuts'
import { formatKstTime } from '@/lib/time'
import { cn } from '@/lib/utils'

const MENU_ICON: Record<string, ComponentType<SVGProps<SVGSVGElement>>> = {
  '/overview': LayoutDashboardIcon,
  '/board': KanbanIcon,
  '/issues': ListIcon,
  '/activity': ActivityIcon,
  '/stages': LayersIcon,
}

const menuLinkClass = ({ isActive }: { isActive: boolean }) =>
  cn(
    'flex h-8 items-center gap-2.5 rounded-md px-2 text-[0.8125rem] transition-colors',
    isActive ? 'bg-sidebar-accent font-medium text-sidebar-accent-foreground' : 'text-muted-foreground hover:bg-sidebar-accent/60 hover:text-foreground',
  )

function Brand() {
  return (
    <div className="flex h-9 w-full items-center gap-2 px-2">
      <div className="flex size-6 shrink-0 items-center justify-center rounded-md bg-primary text-[0.6875rem] font-bold text-primary-foreground">ab</div>
      <div className="min-w-0 flex-1 leading-tight">
        <div className="truncate text-[0.8125rem] font-semibold">agent-board</div>
        <div className="truncate font-mono text-[0.625rem] text-muted-foreground">{window.location.host}</div>
      </div>
    </div>
  )
}

export function ProjectMenuActions({
  current,
  onCreate,
  onEdit,
  onDelete,
}: {
  current: Project | null
  onCreate: () => void
  onEdit: (p: Project) => void
  onDelete: (p: Project) => void
}) {
  return (
    <>
      <DropdownMenuItem onSelect={onCreate}>
        <PlusIcon />새 프로젝트
      </DropdownMenuItem>
      {current ? (
        <>
          <DropdownMenuItem onSelect={() => onEdit(current)}>
            <SettingsIcon />
            {current.key} 설정
          </DropdownMenuItem>
          {current.status !== 'deleted' ? (
            <DropdownMenuItem variant="destructive" onSelect={() => onDelete(current)}>
              <Trash2Icon />
              {current.key} 삭제
            </DropdownMenuItem>
          ) : null}
        </>
      ) : null}
    </>
  )
}

function ProjectSwitcher({
  onCreate,
  onEdit,
  onDelete,
}: {
  onCreate: () => void
  onEdit: (p: Project) => void
  onDelete: (p: Project) => void
}) {
  const { project, selectProject } = useAppState()
  const projects = useProjects()
  const items = projects.data?.items ?? []
  const current = items.find((p) => p.key === project) ?? null
  const sorted = [...items].sort((a, b) => (a.status === b.status ? a.key.localeCompare(b.key) : a.status === 'active' ? -1 : 1))

  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <button
          type="button"
          className="flex h-8 w-full cursor-pointer items-center gap-2 rounded-md border border-sidebar-border bg-sidebar-accent/50 px-2 text-left text-[0.8125rem] outline-none hover:bg-sidebar-accent focus-visible:ring-2 focus-visible:ring-ring"
        >
          <FolderIcon className="size-3.5 shrink-0 text-muted-foreground" />
          <span className="min-w-0 flex-1 truncate">
            {project ? (
              <>
                <span className="font-mono text-xs font-medium">{project}</span>
                {current ? <span className="ml-1.5 text-muted-foreground">{current.name}</span> : null}
              </>
            ) : (
              '전체 프로젝트'
            )}
          </span>
          {current && current.status !== 'active' ? <Badge variant="warning">{PROJECT_STATUS_LABEL[current.status]}</Badge> : null}
          <ChevronsUpDownIcon className="size-3.5 shrink-0 text-muted-foreground" />
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start" className="w-[var(--radix-dropdown-menu-trigger-width)] min-w-56">
        <DropdownMenuLabel>프로젝트</DropdownMenuLabel>
        <DropdownMenuRadioGroup value={project ?? ''} onValueChange={(v) => selectProject(v || null)}>
          <DropdownMenuRadioItem value="">전체 프로젝트</DropdownMenuRadioItem>
          {sorted.map((p) => (
            <DropdownMenuRadioItem key={p.key} value={p.key}>
              <span className="font-mono text-xs font-medium">{p.key}</span>
              <span className="truncate text-muted-foreground">{p.name}</span>
              {p.status !== 'active' ? (
                <Badge variant="outline" className="ml-auto">
                  {PROJECT_STATUS_LABEL[p.status]}
                </Badge>
              ) : null}
            </DropdownMenuRadioItem>
          ))}
        </DropdownMenuRadioGroup>
        {projects.isError ? <div className="px-2 py-1.5 text-[0.6875rem] text-destructive">프로젝트 목록을 불러오지 못했습니다.</div> : null}
        <DropdownMenuSeparator />
        <ProjectMenuActions current={current} onCreate={onCreate} onEdit={onEdit} onDelete={onDelete} />
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

/** 현재 행위자. 쿠키 세션 인증에서는 본인 사용자로 고정되고, 레거시 모드에서 사용자 행위자가 둘 이상이면 눌러서 바꿀 수 있다. */
function ActorSwitcher() {
  const { actor, authStatus, selectActor } = useAppState()
  const actors = useActors()
  const users = actors.data ? userActorIds(actors.data.items) : []
  const name = <span className="font-mono text-foreground/80">{actor}</span>
  if (authStatus === 'authenticated')
    return (
      <span className="flex min-w-0 items-center gap-1">
        <span className="truncate">사용자 {name}</span>
      </span>
    )
  // 목록이 도착해도 폭이 바뀌지 않도록, 바꿀 수 없을 때도 아이콘 자리를 비워 둔다.
  if (!actor || !canSwitchActor(users))
    return (
      <span className="flex min-w-0 items-center gap-1">
        <span className="truncate">행위자 {name}</span>
        <span className="size-3 shrink-0" />
      </span>
    )
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <button type="button" className="flex min-w-0 cursor-pointer items-center gap-1 rounded-sm outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring" title="행위자 바꾸기">
          <span className="truncate">행위자 {name}</span>
          <ChevronsUpDownIcon className="size-3 shrink-0" />
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start" side="top">
        <DropdownMenuLabel>행위자</DropdownMenuLabel>
        <DropdownMenuRadioGroup value={actor} onValueChange={selectActor}>
          {users.map((u) => (
            <DropdownMenuRadioItem key={u} value={u} className="font-mono">
              {u}
            </DropdownMenuRadioItem>
          ))}
        </DropdownMenuRadioGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

export function ConnectionStatus() {
  const status = useConnection()
  if (status.error) {
    return (
      <div className="flex items-start gap-1.5 text-[0.6875rem] text-rose-400">
        <span className="mt-1 size-1.5 shrink-0 rounded-full bg-rose-400" />
        <span className="leading-snug">{status.error.message}</span>
      </div>
    )
  }
  const isConnected = status.stream === 'connected'
  const isReconnecting = status.stream === 'reconnecting'
  const label = isConnected ? '실시간 연결' : isReconnecting ? '다시 연결 중' : '실시간 연결 중'
  const dotClass = isConnected ? 'bg-emerald-400' : isReconnecting ? 'bg-amber-400' : 'bg-sky-400'
  return (
    <div className="flex items-center gap-1.5 text-[0.6875rem] text-muted-foreground">
      <span className="relative flex size-1.5 shrink-0">
        {isConnected ? <span className={cn('absolute inline-flex size-full animate-ping rounded-full opacity-60', dotClass)} /> : null}
        <span className={cn('relative inline-flex size-1.5 rounded-full', dotClass)} />
      </span>
      <span className="truncate">{label}</span>
      {status.lastOkAt ? <span className="ml-auto shrink-0 font-mono tabular-nums">{formatKstTime(new Date(status.lastOkAt).toISOString())}</span> : null}
    </div>
  )
}

export function Sidebar() {
  const { authStatus, authSession, logout, project, selectProject } = useAppState()
  const [newIssue, setNewIssue] = useState(false)
  const [createProject, setCreateProject] = useState(false)
  const [editProject, setEditProject] = useState<Project | null>(null)
  const [deleteProject, setDeleteProject] = useState<Project | null>(null)
  const isLocalMode = authSession?.local_mode === true
  const isNoAuth = authSession?.auth_mode === 'none' || isLocalMode
  const showPasskeyNudge =
    authStatus === 'authenticated' && authSession != null && !isNoAuth && !authSession.has_passkey

  return (
    <aside className="flex w-60 shrink-0 flex-col border-r border-sidebar-border bg-sidebar text-sidebar-foreground">
      <div className="p-2">
        <Brand />
      </div>
      <div className="space-y-2 px-3">
        <ProjectSwitcher onCreate={() => setCreateProject(true)} onEdit={setEditProject} onDelete={setDeleteProject} />
        <Button variant="secondary" size="sm" className="w-full justify-start" onClick={() => setNewIssue(true)}>
          <PlusIcon />새 이슈
        </Button>
      </div>

      <nav className="mt-4 space-y-0.5 px-2">
        {MENU_SHORTCUTS.map((m) => {
          const Icon = MENU_ICON[m.path]
          return (
            <NavLink key={m.path} to={m.path} className={menuLinkClass}>
              <Icon className="size-4" />
              <span className="flex-1">{m.label}</span>
              <Kbd>{m.key}</Kbd>
            </NavLink>
          )
        })}
        {/* 단축키 없이 메뉴만 둔다. MENU_SHORTCUTS에는 넣지 않는다. */}
        <NavLink to="/sessions" className={menuLinkClass}>
          <TerminalIcon className="size-4" />
          <span className="flex-1">세션</span>
        </NavLink>
        <NavLink to="/messages" className={menuLinkClass}>
          <MessageSquareIcon className="size-4" />
          <span className="flex-1">메시지</span>
        </NavLink>
        <NavLink to="/documents" className={menuLinkClass}>
          <BookOpenIcon className="size-4" />
          <span className="flex-1">기록</span>
        </NavLink>
        <NavLink to="/context" className={menuLinkClass}>
          <SearchIcon className="size-4" />
          <span className="flex-1">통합 조회</span>
        </NavLink>
        <NavLink to="/commits" className={menuLinkClass}>
          <GitCommitHorizontalIcon className="size-4" />
          <span className="flex-1">커밋 조회</span>
        </NavLink>
        <NavLink to="/specs" className={menuLinkClass}>
          <FileTextIcon className="size-4" />
          <span className="flex-1">스펙</span>
        </NavLink>
        <NavLink to="/review" className={menuLinkClass}>
          <GitPullRequestIcon className="size-4" />
          <span className="flex-1">연결 검토</span>
        </NavLink>
        <NavLink to="/actors" className={menuLinkClass}>
          <UsersIcon className="size-4" />
          <span className="flex-1">행위자</span>
        </NavLink>
        <NavLink to="/tokens" className={menuLinkClass}>
          <KeyRoundIcon className="size-4" />
          <span className="flex-1">접속 토큰</span>
        </NavLink>
      </nav>

      <div className="mt-auto space-y-2 border-t border-sidebar-border p-3">
        <ConnectionStatus />
        {showPasskeyNudge ? (
          <Link
            to="/actors"
            className="flex items-center gap-1.5 rounded-md border border-amber-500/30 bg-amber-500/10 px-2 py-1 text-[0.6875rem] font-medium text-amber-300 transition-colors hover:bg-amber-500/15"
          >
            <KeyRoundIcon className="size-3 shrink-0" />
            <span className="truncate">패스키 등록하기</span>
          </Link>
        ) : null}
        <div className="flex items-center gap-2 text-[0.6875rem] text-muted-foreground">
          <span className="size-2 shrink-0 rounded-full bg-sky-400" />
          <ActorSwitcher />
          {isLocalMode ? (
            <span className="ml-auto shrink-0 rounded bg-muted px-1.5 py-0.5 text-[0.625rem] text-muted-foreground">
              로컬 자동 접속
            </span>
          ) : isNoAuth ? null : (
            <Button
              variant="ghost"
              size="xs"
              className="ml-auto"
              onClick={logout}
              title={authStatus === 'authenticated' ? '로그아웃하고 로그인 화면으로' : '토큰을 지우고 로그인 화면으로'}
            >
              <LogOutIcon />
              로그아웃
            </Button>
          )}
        </div>
      </div>

      <IssueCreateDialog open={newIssue} onOpenChange={setNewIssue} />
      <ProjectDialog open={createProject} onOpenChange={setCreateProject} onCreated={(p) => selectProject(p.key)} />
      <ProjectDialog open={editProject !== null} onOpenChange={(o) => !o && setEditProject(null)} project={editProject ?? undefined} />
      <ProjectDeleteDialog
        open={deleteProject !== null}
        onOpenChange={(o) => !o && setDeleteProject(null)}
        project={deleteProject}
        onDeleted={(p) => {
          if (p.key === project) selectProject(null)
        }}
      />
    </aside>
  )
}
