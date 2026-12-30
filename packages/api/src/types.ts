import type { components, operations, paths } from "./generated.js";

export type { components, operations, paths };

export type Schemas = components["schemas"];

export type Health = Schemas["Health"];
export type SystemStatus = Schemas["SystemStatus"];
export type ProblemDetails = Schemas["Problem"];
export type EventPage = Schemas["EventPage"];
export type SystemEvent = Schemas["SystemEvent"];
export type SystemStartedEvent = Schemas["SystemStartedEvent"];

export type InstanceStatus = Schemas["InstanceStatus"];
export type SetupInput = Schemas["SetupInput"];
export type LoginInput = Schemas["LoginInput"];
export type PairInput = Schemas["PairInput"];
export type RefreshInput = Schemas["RefreshInput"];
export type TokenPair = Schemas["TokenPair"];

export type Account = Schemas["Account"];
export type UpdateAccountInput = Schemas["UpdateAccountInput"];
export type AccountPreferences = Schemas["AccountPreferences"];
export type UpdateAccountPreferencesInput =
  Schemas["UpdateAccountPreferencesInput"];

export type AgentCredential = Schemas["AgentCredential"];
export type AgentCredentialList = Schemas["AgentCredentialList"];
export type SaveAgentCredentialInput = Schemas["SaveAgentCredentialInput"];

export type LLMProfile = Schemas["LLMProfile"];
export type LLMProfileList = Schemas["LLMProfileList"];
export type UpdateLLMProfileInput = Schemas["UpdateLLMProfileInput"];

export type GitSource = Schemas["GitSource"];
export type GitSourceList = Schemas["GitSourceList"];
export type GitRepository = Schemas["GitRepository"];
export type GitRepositoryList = Schemas["GitRepositoryList"];

export type Project = Schemas["Project"];
export type ProjectList = Schemas["ProjectList"];
export type CreateProjectInput = Schemas["CreateProjectInput"];
export type UpdateProjectInput = Schemas["UpdateProjectInput"];

export type SandboxImage = Schemas["SandboxImage"];
export type SandboxImageList = Schemas["SandboxImageList"];

export type SessionLifecycle = Schemas["SessionLifecycle"];
export type SessionLifecycleCounts = Schemas["SessionLifecycleCounts"];
export type SessionApproval = Schemas["SessionApproval"];
export type SessionHarness = Schemas["SessionHarness"];
export type Session = Schemas["Session"];
export type SessionList = Schemas["SessionList"];
export type CreateSessionInput = Schemas["CreateSessionInput"];
export type UpdateSessionInput = Schemas["UpdateSessionInput"];
export type SessionCommandList = Schemas["SessionCommandList"];
export type SessionFileList = Schemas["SessionFileList"];
export type SessionAttachment = Schemas["SessionAttachment"];
export type SessionEvent = Schemas["SessionEvent"];
export type SessionEventPage = Schemas["SessionEventPage"];
export type SessionStreamFrame = Schemas["SessionStreamFrame"];
export type BrowserStreamFrame = Schemas["BrowserStreamFrame"];
export type BrowserViewMode = Schemas["BrowserViewMode"];
export type SendMessageInput = Schemas["SendMessageInput"];
export type ReplyPermissionInput = Schemas["ReplyPermissionInput"];
export type SessionChanges = Schemas["SessionChanges"];
export type SessionPullRequestView = Schemas["SessionPullRequestView"];
export type SessionPRDraft = Schemas["SessionPRDraft"];
export type SubmitPullRequestInput = Schemas["SubmitPullRequestInput"];
export type SessionPullRequestSync = Schemas["SessionPullRequestSync"];
export type PushBranchInput = Schemas["PushBranchInput"];
export type SessionMetrics = Schemas["SessionMetrics"];

export type TaskInput = Schemas["TaskInput"];
export type TaskMode = Schemas["TaskMode"];
export type TaskBoard = Schemas["TaskBoard"];
export type AgentTask = Schemas["AgentTask"];

export type MonitoringRange = Schemas["MonitoringRange"];
export type MonitoringSummary = Schemas["MonitoringSummary"];
export type MonitoringSeries = Schemas["MonitoringSeries"];

export type OnboardingStepStatus = Schemas["OnboardingStepStatus"];
export type OnboardingStepsSummary = Schemas["OnboardingStepsSummary"];
export type OnboardingState = Schemas["OnboardingState"];

export type RecoveryVerifyInput = Schemas["RecoveryVerifyInput"];
export type RecoveryTicket = Schemas["RecoveryTicket"];
export type RecoveryResetInput = Schemas["RecoveryResetInput"];

export type PairingCodeInput = Schemas["PairingCodeInput"];
export type PairingCodeResponse = Schemas["PairingCodeResponse"];

export type DeviceKind = Schemas["DeviceKind"];
export type DeviceStatus = Schemas["DeviceStatus"];
export type Device = Schemas["Device"];
export type DeviceList = Schemas["DeviceList"];
export type RenameDeviceInput = Schemas["RenameDeviceInput"];

export type GitProviderCatalogItem = Schemas["GitProviderCatalogItem"];
export type GitConnectionStatus = Schemas["GitConnectionStatus"];
export type GitConnection = Schemas["GitConnection"];
export type GitConnectionList = Schemas["GitConnectionList"];
export type UpsertGitConnectionInput = Schemas["UpsertGitConnectionInput"];
export type UpdateGitConnectionInput = Schemas["UpdateGitConnectionInput"];

export type LLMProviderCatalogItem = Schemas["LLMProviderCatalogItem"];
export type LLMConnection = Schemas["LLMConnection"];
export type LLMConnectionList = Schemas["LLMConnectionList"];
export type CreateLLMConnectionInput = Schemas["CreateLLMConnectionInput"];
export type UpdateLLMConnectionInput = Schemas["UpdateLLMConnectionInput"];
export type StartLLMAuthSessionInput = Schemas["StartLLMAuthSessionInput"];
export type SubmitLLMAuthCodeInput = Schemas["SubmitLLMAuthCodeInput"];
export type LLMAuthSessionStatus = Schemas["LLMAuthSessionStatus"];
export type LLMAuthSession = Schemas["LLMAuthSession"];

export type HarnessStatus = Schemas["HarnessStatus"];
export type HarnessList = Schemas["HarnessList"];
export type UpdateHarnessSettingsInput = Schemas["UpdateHarnessSettingsInput"];

export type SessionEditorLaunch = Schemas["SessionEditorLaunch"];

export type AuthTokens = {
  accessToken: string;
  refreshToken: string;
};

export type RequestOptions = {
  signal?: AbortSignal;
};

export type PageParams = RequestOptions & {
  cursor?: string;
  limit?: number;
};

export type SessionListQuery = NonNullable<
  operations["listSessions"]["parameters"]["query"]
>;

export type SessionListParams = PageParams & {
  projectId?: string;
  query?: string;
  sort?: SessionListQuery["sort"];
  filter?: SessionListQuery["filter"];
};

export type SendMessagePayload = string | SendMessageInput;

/**
 * Cross-platform file descriptor for multipart attachment uploads:
 * pass a standard Web Blob/File in browsers or `{ uri, name, type }` in React Native.
 */
export type AttachmentUploadFile =
  { file: Blob; name?: string } | { uri: string; name: string; type: string };
