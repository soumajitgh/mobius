import type { components, operations, paths } from "./generated.js";

export type { components, operations, paths };

type Schemas = components["schemas"];

// Core / System
export type Problem = Schemas["Problem"];
export type ProblemDetails = Schemas["Problem"];
export type Health = Schemas["Health"];
export type SystemStatus = Schemas["SystemStatus"];
export type SystemEvent = Schemas["SystemEvent"];
export type SystemStartedEvent = Schemas["SystemStartedEvent"];
export type SystemStartedPayload = Schemas["SystemStartedPayload"];
export type EventPage = Schemas["EventPage"];

// Auth & Account
export type InstanceStatus = Schemas["InstanceStatus"];
export type SetupInput = Schemas["SetupInput"];
export type LoginInput = Schemas["LoginInput"];
export type PairInput = Schemas["PairInput"];
export type PairingCodeInput = Schemas["PairingCodeInput"];
export type PairingCodeResponse = Schemas["PairingCodeResponse"];
export type RefreshInput = Schemas["RefreshInput"];
export type TokenPair = Schemas["TokenPair"];
export type ChangePasswordInput = Schemas["ChangePasswordInput"];
export type RecoveryVerifyInput = Schemas["RecoveryVerifyInput"];
export type RecoveryTicket = Schemas["RecoveryTicket"];
export type RecoveryResetInput = Schemas["RecoveryResetInput"];
export type Account = Schemas["Account"];
export type UpdateAccountInput = Schemas["UpdateAccountInput"];
export type AccountPreferences = Schemas["AccountPreferences"];
export type UpdateAccountPreferencesInput =
  Schemas["UpdateAccountPreferencesInput"];
export type OnboardingState = Schemas["OnboardingState"];
export type OnboardingStepStatus = Schemas["OnboardingStepStatus"];
export type OnboardingStepsSummary = Schemas["OnboardingStepsSummary"];

// Auth Sessions (Devices)
export type Device = Schemas["Device"];
export type DeviceKind = Schemas["DeviceKind"];
export type DeviceStatus = Schemas["DeviceStatus"];
export type DeviceList = Schemas["DeviceList"];
export type RenameDeviceInput = Schemas["RenameDeviceInput"];
export type UpdateCurrentAuthSessionInput =
  Schemas["UpdateCurrentAuthSessionInput"];

// Providers & Connections (Git & LLM)
export type Provider = Schemas["Provider"];
export type ProviderCapabilities = Schemas["ProviderCapabilities"];
export type ProviderList = Schemas["ProviderList"];
export type ProviderConnection = Schemas["ProviderConnection"];
export type ProviderConnectionList = Schemas["ProviderConnectionList"];
export type GitConnectionDetails = Schemas["GitConnectionDetails"];
export type LLMConnectionDetails = Schemas["LLMConnectionDetails"];
export type CreateProviderConnectionInput =
  Schemas["CreateProviderConnectionInput"];
export type UpdateProviderConnectionInput =
  Schemas["UpdateProviderConnectionInput"];
export type GitRepository = Schemas["GitRepository"];
export type GitRepositoryList = Schemas["GitRepositoryList"];
export type LLMAuthSession = Schemas["LLMAuthSession"];
export type LLMAuthSessionStatus = Schemas["LLMAuthSessionStatus"];
export type StartLLMAuthSessionInput = Schemas["StartLLMAuthSessionInput"];
export type SubmitLLMAuthCodeInput = Schemas["SubmitLLMAuthCodeInput"];

// Models & LLM Profiles
export type Model = Schemas["Model"];
export type ModelList = Schemas["ModelList"];
export type LLMProfile = Schemas["LLMProfile"];
export type LLMProfileList = Schemas["LLMProfileList"];
export type CreateProfileInput = Schemas["CreateProfileInput"];
export type UpdateLLMProfileInput = Schemas["UpdateLLMProfileInput"];

// Harnesses & Sandboxes
export type SessionHarness = Schemas["SessionHarness"];
export type HarnessStatus = Schemas["HarnessStatus"];
export type HarnessList = Schemas["HarnessList"];
export type HarnessUpdate = Schemas["HarnessUpdate"];
export type UpdateHarnessSettingsInput = Schemas["UpdateHarnessSettingsInput"];
export type SandboxImage = Schemas["SandboxImage"];
export type SandboxImageList = Schemas["SandboxImageList"];

// Projects
export type Project = Schemas["Project"];
export type ProjectList = Schemas["ProjectList"];
export type CreateProjectInput = Schemas["CreateProjectInput"];
export type UpdateProjectInput = Schemas["UpdateProjectInput"];

// Sessions & Conversation
export type Session = Schemas["Session"];
export type SessionLifecycle = Schemas["SessionLifecycle"];
export type SessionLifecycleCounts = Schemas["SessionLifecycleCounts"];
export type SessionApproval = Schemas["SessionApproval"];
export type SessionList = Schemas["SessionList"];
export type CreateSessionInput = Schemas["CreateSessionInput"];
export type UpdateSessionInput = Schemas["UpdateSessionInput"];
export type SendMessageInput = Schemas["SendMessageInput"];
export type SessionTurn = Schemas["SessionTurn"];
export type SessionEvent = Schemas["SessionEvent"];
export type SessionEventPage = Schemas["SessionEventPage"];
export type SessionStreamFrame = Schemas["SessionStreamFrame"];
export type SessionProfileRef = Schemas["SessionProfileRef"];
export type SessionPromptCapabilities = Schemas["SessionPromptCapabilities"];
export type SessionBrowserStatus = Schemas["SessionBrowserStatus"];
export type SessionToolCall = Schemas["SessionToolCall"];
export type SessionToolContent = Schemas["SessionToolContent"];
export type SessionPlanEntry = Schemas["SessionPlanEntry"];
export type SessionPermission = Schemas["SessionPermission"];
export type SessionPermissionOption = Schemas["SessionPermissionOption"];
export type ReplyPermissionInput = Schemas["ReplyPermissionInput"];
export type SessionCommand = Schemas["SessionCommand"];
export type SessionCommandList = Schemas["SessionCommandList"];
export type SessionWorkspaceFile = Schemas["SessionWorkspaceFile"];
export type SessionFileList = Schemas["SessionFileList"];
export type SessionFileReference = Schemas["SessionFileReference"];
export type SessionAttachment = Schemas["SessionAttachment"];
export type SessionChangeFile = Schemas["SessionChangeFile"];
export type SessionChangeHunk = Schemas["SessionChangeHunk"];
export type SessionChangeLine = Schemas["SessionChangeLine"];
export type SessionChanges = Schemas["SessionChanges"];
export type SessionGitCommit = Schemas["SessionGitCommit"];
export type SessionPullRequest = Schemas["SessionPullRequest"];
export type SessionPullRequestView = Schemas["SessionPullRequestView"];
export type SessionPRDraft = Schemas["SessionPRDraft"];
export type SubmitPullRequestInput = Schemas["SubmitPullRequestInput"];
export type SessionPullRequestSync = Schemas["SessionPullRequestSync"];
export type PushBranchInput = Schemas["PushBranchInput"];
export type SessionEditorLaunch = Schemas["SessionEditorLaunch"];
export type SessionMetrics = Schemas["SessionMetrics"];

// Browser Stream
export type BrowserViewMode = Schemas["BrowserViewMode"];
export type BrowserTab = Schemas["BrowserTab"];
export type BrowserState = Schemas["BrowserState"];
export type BrowserImage = Schemas["BrowserImage"];
export type BrowserStreamFrame = Schemas["BrowserStreamFrame"];
export type BrowserStreamMessage = Schemas["BrowserStreamMessage"];

// Tasks
export type TaskMode = Schemas["TaskMode"];
export type AgentTask = Schemas["AgentTask"];
export type TaskList = Schemas["TaskList"];
export type TaskBoard = Schemas["TaskBoard"];
export type TaskInput = Schemas["TaskInput"];

// Monitoring
export type MonitoringRange = Schemas["MonitoringRange"];
export type MonitoringRangeOption = Schemas["MonitoringRangeOption"];
export type MonitoringHost = Schemas["MonitoringHost"];
export type MonitoringSandbox = Schemas["MonitoringSandbox"];
export type MonitoringSummary = Schemas["MonitoringSummary"];
export type MonitoringEvent = Schemas["MonitoringEvent"];
export type MonitoringHostSeries = Schemas["MonitoringHostSeries"];
export type MonitoringSandboxSeries = Schemas["MonitoringSandboxSeries"];
export type MonitoringSeriesColumn = Schemas["MonitoringSeriesColumn"];
export type MonitoringSeries = Schemas["MonitoringSeries"];

// Operation-derived query parameter types
export type AuthSessionsQuery = NonNullable<
  operations["listAuthSessions"]["parameters"]["query"]
>;
export type DeviceFilter = NonNullable<AuthSessionsQuery["filter"]>;

export type ProvidersQuery = NonNullable<
  operations["listProviders"]["parameters"]["query"]
>;
export type ProviderCategory = NonNullable<ProvidersQuery["category"]>;

export type ProviderConnectionsQuery = NonNullable<
  operations["listProviderConnections"]["parameters"]["query"]
>;

export type GitRepositoriesQuery = NonNullable<
  operations["listGitRepositories"]["parameters"]["query"]
>;

export type ProjectsListQuery = NonNullable<
  operations["listProjects"]["parameters"]["query"]
>;

export type SessionListQuery = NonNullable<
  operations["listSessions"]["parameters"]["query"]
>;

export type SessionEventsQuery = NonNullable<
  operations["listSessionEvents"]["parameters"]["query"]
>;

export type SessionChangesQuery = NonNullable<
  operations["getSessionChanges"]["parameters"]["query"]
>;

export type SessionMetricsQuery = NonNullable<
  operations["getSessionMetrics"]["parameters"]["query"]
>;

export type TasksListQuery = NonNullable<
  operations["listTasks"]["parameters"]["query"]
>;
export type TaskStatus = NonNullable<TasksListQuery["status"]>;

export type MonitoringSeriesQuery = NonNullable<
  operations["getMonitoringSeries"]["parameters"]["query"]
>;

export type SystemEventsQuery = NonNullable<
  operations["getSystemEvents"]["parameters"]["query"]
>;

// Client helpers
export type RequestOptions = {
  signal?: AbortSignal;
};

export type IdempotentRequestOptions = RequestOptions & {
  idempotencyKey?: string;
};

export type AuthTokens = {
  accessToken: string;
  refreshToken: string;
};

export type SendMessagePayload = string | SendMessageInput;

/**
 * Cross-platform file representation for multipart uploads:
 * - Browser: standard `File` or `Blob` (with optional `name`)
 * - React Native: `{ uri, name, type }`
 */
export type AttachmentUploadFile =
  | File
  | (Blob & { name?: string })
  | { uri: string; name: string; type: string };
