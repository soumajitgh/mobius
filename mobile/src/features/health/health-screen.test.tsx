import { fireEvent, render, screen } from "@testing-library/react-native";
import { SafeAreaProvider } from "react-native-safe-area-context";

import { HealthScreen } from "./health-screen";

const frame = { x: 0, y: 0, width: 400, height: 800 };
const insets = { top: 0, bottom: 0, left: 0, right: 0 };
const originalUrl = process.env.EXPO_PUBLIC_API_URL;

function view() {
  return render(
    <SafeAreaProvider initialMetrics={{ frame, insets }}>
      <HealthScreen />
    </SafeAreaProvider>,
  );
}

function healthy() {
  return new Response(JSON.stringify({ status: "ok" }), { status: 200 });
}

beforeEach(() => {
  process.env.EXPO_PUBLIC_API_URL = "http://127.0.0.1:8080";
});

afterEach(() => {
  jest.restoreAllMocks();
  if (originalUrl === undefined) delete process.env.EXPO_PUBLIC_API_URL;
  else process.env.EXPO_PUBLIC_API_URL = originalUrl;
});

it("shows loading and then online after fetching the configured endpoint", async () => {
  const fetchMock = jest.spyOn(global, "fetch").mockResolvedValue(healthy());
  await view();
  expect(await screen.findByText("Backend online")).toBeVisible();
  expect(fetchMock).toHaveBeenCalledWith(
    "http://127.0.0.1:8080/healthz",
    expect.objectContaining({ method: "GET" }),
  );
});

it("shows a failure and successfully retries", async () => {
  const fetchMock = jest
    .spyOn(global, "fetch")
    .mockResolvedValueOnce(new Response(null, { status: 503 }))
    .mockResolvedValueOnce(healthy());
  await view();
  expect(await screen.findByText("Backend returned HTTP 503.")).toBeVisible();
  await fireEvent.press(screen.getByRole("button", { name: "Retry" }));
  expect(await screen.findByText("Backend online")).toBeVisible();
  expect(fetchMock).toHaveBeenCalledTimes(2);
});

it("shows loading while the request is pending and aborts it on unmount", async () => {
  const fetchMock = jest.spyOn(global, "fetch").mockImplementation(
    (_url, options) =>
      new Promise((_resolve, reject) => {
        options?.signal?.addEventListener("abort", () =>
          reject(new Error("aborted")),
        );
      }),
  );
  const page = await view();
  expect(screen.getByText("Checking backend…")).toBeVisible();
  await page.unmount();
  expect(fetchMock.mock.calls[0][1]?.signal?.aborted).toBe(true);
});

it.each([
  undefined,
  "file:///tmp",
  "http://user:password@localhost",
  "http://localhost/api",
  "http://localhost:99999",
])("shows a configuration error for %s", async (url) => {
  if (url === undefined) delete process.env.EXPO_PUBLIC_API_URL;
  else process.env.EXPO_PUBLIC_API_URL = url;
  const fetchMock = jest.spyOn(global, "fetch");
  await view();
  expect(screen.getByText("API configuration needed")).toBeVisible();
  expect(fetchMock).not.toHaveBeenCalled();
});
