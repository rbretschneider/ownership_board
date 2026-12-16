import type { HttpClient } from "./httpClient";
import type {
  QuarantinedTest,
  BuildHost, BuildHostEdit, BuildHostEvent, BuildHostPairingCode, RegisteredRunnersSnapshot,
  AccountUsage,
  Answer,
  ApproveInput,
  AuthStatus,
  Board,
  BoardSettings,
  CreatedToken,
  ManagerFlag,
  ManagerSession,
  ManagerStatus,
  CreateTicket,
  EditTicket,
  LaneId,
  ManualRepoInput,
  Repo,
  RepoEdit,
  BitbucketConnectionInput,
  Connection,
  ConnectionProvider,
  DeviceFlow,
  DevicePoll,
  DecisionInput,
  ForgejoConnectionInput,
  RelationInput,
  RelationKind,
  RequestChangesInput,
  PRStatusSnapshot,
  RunnersSnapshot,
  TicketDetail,
  TicketSummary,
  StatsReport,
  Team,
  RunnerName,
  Token,
  User,
  WorkLinkInput,
} from "./types";

/** Query for GET /work-links: a commit sha prefix (7–40 hex) or a PR URL. */
export type WorkLookup = { sha: string } | { url: string };

/**
 * Board filter by repository: all tickets, tickets without a repo, or one
 * repo's tickets.
 */
export type RepoFilter = { kind: "all" } | { kind: "none" } | { kind: "repo"; id: number };

/** Typed access to every endpoint the web UI uses. */
export interface BoardApi {
 buildHosts(): Promise<BuildHost[]>;
 issueBuildHostCode(): Promise<BuildHostPairingCode>;
 approveBuildHost(id:number,input:Pick<BuildHostEdit,"capabilities"|"max_parallel">):Promise<BuildHost>;
 editBuildHost(id:number,input:BuildHostEdit):Promise<BuildHost>;
 revokeBuildHost(id:number):Promise<BuildHost>;
 buildHostEvents(id:number):Promise<BuildHostEvent[]>;
 registeredRunners():Promise<RegisteredRunnersSnapshot>;
  accountUsage(): Promise<AccountUsage>;
  /** The Windows build host's live slots and queue. */
  runners(): Promise<RunnersSnapshot>;
  /** What each open board pull request is waiting for (CI, merge, repair). */
  prs(): Promise<PRStatusSnapshot>;
  /** Delivery metrics over the last `days` local days (1–365). */
  stats(days: number): Promise<StatsReport>;
  authStatus(): Promise<AuthStatus>;
  setup(input: { name: string; email: string; password: string }): Promise<User>;
  login(input: { email: string; password: string }): Promise<User>;
  logout(): Promise<void>;
  board(filter: RepoFilter): Promise<Board>;
  ticket(id: number): Promise<TicketDetail>;
  deployTicket(id: number): Promise<TicketDetail>;
  createTicket(input: CreateTicket): Promise<TicketDetail>;
  editTicket(id: number, input: EditTicket): Promise<TicketDetail>;
  moveTicket(id: number, lane: LaneId, afterId: number | null): Promise<TicketDetail>;
  comment(id: number, body: string): Promise<TicketDetail>;
  /** Owner rewrite of the spec in any stage; it becomes a new, unapproved revision. */
  saveSpec(id: number, spec: string): Promise<TicketDetail>;
  /** Owner rewrite of the design in any stage; it becomes a new, unapproved revision. */
  saveDesign(id: number, design: string): Promise<TicketDetail>;
  answer(id: number, answers: Answer[]): Promise<TicketDetail>;
  /** Resolves a checkpoint; 409 when the stage or revision changed. */
  approve(id: number, input: ApproveInput): Promise<TicketDetail>;
  /** Sends a checkpoint back with a required comment; 409 as for approve. */
  requestChanges(id: number, input: RequestChangesInput): Promise<TicketDetail>;
  /** Clears Blocked; an empty comment sends none. */
  unblock(id: number, comment: string): Promise<TicketDetail>;
  deleteTicket(id: number): Promise<void>;
  /** Takes deployed tickets off the board, all or none; 409 when one is not deployed. */
  archiveTickets(ids: number[]): Promise<void>;
  addWorkLink(id: number, input: WorkLinkInput): Promise<TicketDetail>;
  removeWorkLink(id: number, linkId: number): Promise<TicketDetail>;
  /** Tickets a commit or PR belongs to, from recorded work links only. */
  findWork(lookup: WorkLookup): Promise<TicketSummary[]>;
  addDecision(id: number, input: DecisionInput): Promise<TicketDetail>;
  removeDecision(id: number, decisionId: number): Promise<TicketDetail>;
  addRelation(id: number, input: RelationInput): Promise<TicketDetail>;
  removeRelation(id: number, kind: RelationKind, otherId: number): Promise<TicketDetail>;
  repos(): Promise<Repo[]>;
  addRepo(input: ManualRepoInput): Promise<Repo>;
  editRepo(id: number, input: RepoEdit): Promise<Repo>;
  quarantine(repoId: number): Promise<{ tests: QuarantinedTest[] }>;
  releaseQuarantine(repoId: number, test: string): Promise<QuarantinedTest>;
  connections(): Promise<Connection[]>;
  syncConnections(): Promise<Connection[]>;
  startGitHubDevice(): Promise<DeviceFlow>;
  pollGitHubDevice(flowId: string): Promise<DevicePoll>;
  confirmGitHubDevice(flowId: string): Promise<Connection>;
  cancelGitHubDevice(flowId: string): Promise<void>;
  connectForgejo(input: ForgejoConnectionInput): Promise<Connection>;
  connectBitbucket(input: BitbucketConnectionInput): Promise<Connection>;
  /** Turns lending a Forgejo connection's token to board workers on or off. */
  setAgentAccess(provider: ConnectionProvider, allow: boolean): Promise<Connection>;
  disconnect(provider: ConnectionProvider): Promise<void>;
  tokens(): Promise<Token[]>;
  createToken(name: string, isDelegate: boolean, isManager?: boolean): Promise<CreatedToken>;
  managerStatus(): Promise<ManagerStatus>;
  managerFlags(): Promise<{ flags: ManagerFlag[] }>;
  managerSessions(): Promise<{ sessions: ManagerSession[] }>;
  /** The Team view: manager, runners, tickets in flight and build hosts. */
  team(): Promise<Team>;
  /** Cancels a queued or running build job or batch; administrators only. */
  cancelBuildJob(id: string): Promise<void>;
  /** Every runner given a friendly name so far. */
  runnerNames(): Promise<{ runners: RunnerName[] }>;
  /** Renames a runner; people only. */
  renameRunner(worker: string, displayName: string): Promise<RunnerName>;
  revokeToken(id: number): Promise<void>;
  settings(): Promise<BoardSettings>;
  editSettings(input: Partial<BoardSettings>): Promise<BoardSettings>;
}

/** Builds the {@link BoardApi} on top of an {@link HttpClient}. */
export function createBoardApi(http: HttpClient): BoardApi {
  const t = (id: number): string => `/tickets/${id}`;
  return {
    buildHosts: () => http.request("GET","/build-hosts"),
    issueBuildHostCode: () => http.request("POST","/build-hosts/pairing-codes",{}),
    approveBuildHost: (id,input) => http.request("POST",`/build-hosts/${id}/approve`,input),
    editBuildHost: (id,input) => http.request("PATCH",`/build-hosts/${id}`,input),
    revokeBuildHost: (id) => http.request("POST",`/build-hosts/${id}/revoke`,{}),
    buildHostEvents: (id) => http.request("GET",`/build-hosts/${id}/events?latest=true&limit=20`),
    registeredRunners: () => http.request("GET","/build-hosts/runners"),
    accountUsage: () => http.request("GET", "/account-usage"),
    runners: () => http.request("GET", "/runners"),
    prs: () => http.request("GET", "/prs"),
    stats: (days) => http.request("GET", statsQuery(days, new Date())),
    authStatus: () => http.request("GET", "/auth/status"),
    setup: (input) => http.request("POST", "/auth/setup", input),
    login: (input) => http.request("POST", "/auth/login", input),
    logout: () => http.request("POST", "/auth/logout"),
    board: (filter) => http.request("GET", `/board${boardQuery(filter)}`),
    ticket: (id) => http.request("GET", t(id)),
    deployTicket: (id) => http.request("POST", `${t(id)}/deploy`, {}),
    createTicket: (input) => http.request("POST", "/tickets", input),
    editTicket: (id, input) => http.request("PATCH", t(id), input),
    moveTicket: (id, lane, afterId) => http.request("POST", `${t(id)}/move`, { lane, after_id: afterId }),
    comment: (id, body) => http.request("POST", `${t(id)}/comments`, { body }),
    saveSpec: (id, spec) => http.request("PUT", `${t(id)}/spec`, { spec }),
    saveDesign: (id, design) => http.request("PUT", `${t(id)}/design`, { design }),
    answer: (id, answers) => http.request("POST", `${t(id)}/answers`, { answers }),
    approve: (id, input) => http.request("POST", `${t(id)}/approve`, input),
    requestChanges: (id, input) => http.request("POST", `${t(id)}/request-changes`, input),
    unblock: (id, comment) => http.request("POST", `${t(id)}/unblock`, comment === "" ? {} : { comment }),
    deleteTicket: (id) => http.request("DELETE", t(id)),
    archiveTickets: (ids) => http.request("POST", "/tickets/archive", { ticket_ids: ids }),
    addWorkLink: (id, input) => http.request("POST", `${t(id)}/work-links`, input),
    removeWorkLink: (id, linkId) => http.request("DELETE", `${t(id)}/work-links/${linkId}`),
    findWork: (lookup) => http.request("GET", `/work-links${workLookupQuery(lookup)}`),
    addDecision: (id, input) => http.request("POST", `${t(id)}/decisions`, input),
    removeDecision: (id, decisionId) => http.request("DELETE", `${t(id)}/decisions/${decisionId}`),
    addRelation: (id, input) => http.request("POST", `${t(id)}/relations`, input),
    removeRelation: (id, kind, otherId) => http.request("DELETE", `${t(id)}/relations/${kind}/${otherId}`),
    repos: () => http.request("GET", "/repos"),
    addRepo: (input) => http.request("POST", "/repos", input),
    editRepo: (id, input) => http.request("PATCH", `/repos/${id}`, input),
    quarantine: (repoId) => http.request("GET", `/repos/${repoId}/quarantine`),
    releaseQuarantine: (repoId, test) => http.request("POST", `/repos/${repoId}/quarantine/release`, { test }),
    connections: () => http.request("GET", "/connections"),
    syncConnections: () => http.request("POST", "/connections/sync"),
    startGitHubDevice: () => http.request("POST", "/connections/github/device"),
    pollGitHubDevice: (flowId) => http.request("POST", `${deviceFlowPath(flowId)}/poll`),
    confirmGitHubDevice: (flowId) => http.request("POST", `${deviceFlowPath(flowId)}/confirm`),
    cancelGitHubDevice: (flowId) => http.request("DELETE", deviceFlowPath(flowId)),
    connectForgejo: (input) => http.request("PUT", "/connections/forgejo", input),
    connectBitbucket: (input) => http.request("PUT", "/connections/bitbucket", input),
    setAgentAccess: (provider, allow) => http.request("PUT", `/connections/${provider}/agent-access`, { allow_agent_access: allow }),
    disconnect: (provider) => http.request("DELETE", `/connections/${provider}`),
    tokens: () => http.request("GET", "/tokens"),
    createToken: (name, isDelegate, isManager = false) => http.request("POST", "/tokens", { name, is_delegate: isDelegate, is_manager: isManager }),
    managerStatus: () => http.request("GET", "/manager/status"),
    managerFlags: () => http.request("GET", "/manager/flags"),
    managerSessions: () => http.request("GET", "/manager/sessions"),
    team: () => http.request("GET", "/team"),
    cancelBuildJob: async (id) => { await http.request("POST", `/build-jobs/${encodeURIComponent(id)}/cancel`); },
    runnerNames: () => http.request("GET", "/runner-names"),
    renameRunner: (worker, displayName) => http.request("PATCH", `/runner-names/${encodeURIComponent(worker)}`, { display_name: displayName }),
    revokeToken: (id) => http.request("DELETE", `/tokens/${id}`),
    settings: () => http.request("GET", "/settings"),
    editSettings: (input) => http.request("PATCH", "/settings", input),
  };
}

/** Query string for GET /board. */
export function boardQuery(filter: RepoFilter): string {
  switch (filter.kind) {
    case "all":
      return "";
    case "none":
      return "?repo=none";
    case "repo":
      return `?repo=${filter.id}`;
  }
}

/** Path for GET /stats; the browser's UTC offset makes days end at local midnight. */
export function statsQuery(days: number, at: Date): string {
  return `/stats?days=${days}&tz_offset=${-at.getTimezoneOffset()}`;
}

/** Query string for GET /work-links. */
export function workLookupQuery(lookup: WorkLookup): string {
  return "sha" in lookup ? `?sha=${encodeURIComponent(lookup.sha)}` : `?url=${encodeURIComponent(lookup.url)}`;
}

/** Path of one GitHub device flow; the id is opaque, so it is encoded. */
export function deviceFlowPath(flowId: string): string {
  return `/connections/github/device/${encodeURIComponent(flowId)}`;
}
