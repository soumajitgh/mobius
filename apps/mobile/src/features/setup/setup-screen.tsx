import {
  CameraView,
  useCameraPermissions,
  type BarcodeScanningResult,
} from "expo-camera";
import * as Linking from "expo-linking";
import { AlertCircle, ArrowLeft, Camera, RefreshCw } from "lucide-react-native";
import { useCallback, useEffect, useRef, useState } from "react";
import {
  ActivityIndicator,
  KeyboardAvoidingView,
  Platform,
  Pressable,
  ScrollView,
  TextInput,
  View,
} from "react-native";
import { SafeAreaView } from "react-native-safe-area-context";

import { BrandLogo } from "@/shared/components/brand-logo";
import { SegmentedControl } from "@/shared/components/segmented-control";
import { PageTitle } from "@/shared/components/page-title";
import { Box } from "@/shared/ui/box";
import { HStack } from "@/shared/ui/hstack";
import { Text } from "@/shared/ui/text";
import { VStack } from "@/shared/ui/vstack";
import { useAuth } from "@/core/auth/auth-context";
import { parsePairingPayload } from "@/core/auth/pairing";
import { fontFamilies, themeColors } from "@/core/theme/tokens";

import { ScannerFrame, SquareFit, type ScanTarget } from "./scanner-frame";
import { ServerSetupCard } from "./server-setup-card";

type SetupMode = "qr" | "manual";
type ManualMethod = "code" | "credentials";

const inputBaseStyle = {
  color: themeColors.foreground,
  backgroundColor: themeColors.card,
  borderColor: themeColors.border,
  borderWidth: 1,
  borderRadius: 12,
  paddingHorizontal: 12,
  paddingVertical: 11,
  fontSize: 14,
} as const;

export function SetupScreen() {
  const {
    pairWithCode,
    signInWithPassword,
    devAutolinkEnabled,
    devAutolinkActive,
    triggerDevAutolink,
  } = useAuth();

  const [mode, setMode] = useState<SetupMode>("qr");
  const [manualMethod, setManualMethod] = useState<ManualMethod>("code");

  const [permission, requestPermission] = useCameraPermissions();
  const [scanLocked, setScanLocked] = useState(false);
  const [scanTarget, setScanTarget] = useState<ScanTarget | null>(null);

  const [serverUrl, setServerUrl] = useState(
    () => process.env.EXPO_PUBLIC_MOBIUS_MOBILE_API_URL?.trim() ?? "",
  );
  const [pairingCode, setPairingCode] = useState("");
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");

  const [submitting, setSubmitting] = useState(false);
  const [errorMessage, setErrorMessage] = useState<string | null>(null);

  const inFlightRef = useRef(false);
  const handledDeepLinkRef = useRef<string | null>(null);

  const executePairing = useCallback(
    async (targetUrl: string, code: string) => {
      if (inFlightRef.current) return;
      inFlightRef.current = true;
      setSubmitting(true);
      setErrorMessage(null);
      try {
        await pairWithCode(targetUrl, code);
      } catch (error) {
        setErrorMessage(
          error instanceof Error ? error.message : "Pairing failed.",
        );
      } finally {
        inFlightRef.current = false;
        setSubmitting(false);
      }
    },
    [pairWithCode],
  );

  // Support scanning with the system camera and opening mobius://pair?...
  useEffect(() => {
    const handleIncomingUrl = (url: string | null) => {
      if (!url || handledDeepLinkRef.current === url) return;
      const parsed = parsePairingPayload(url);
      if (!parsed) return;
      handledDeepLinkRef.current = url;
      setScanLocked(true);
      setServerUrl(parsed.serverUrl);
      setPairingCode(parsed.code);
      void executePairing(parsed.serverUrl, parsed.code);
    };

    void Linking.getInitialURL().then(handleIncomingUrl);
    const subscription = Linking.addEventListener("url", ({ url }) => {
      handleIncomingUrl(url);
    });
    return () => subscription.remove();
  }, [executePairing]);

  const handleBarcodeScanned = useCallback(
    (result: BarcodeScanningResult) => {
      if (scanLocked || inFlightRef.current) return;
      const parsed = parsePairingPayload(result.data);
      if (!parsed) {
        setScanLocked(true);
        setErrorMessage("Invalid mobius QR code.");
        return;
      }
      setScanLocked(true);
      const { origin, size } = result.bounds;
      setScanTarget({
        x: origin.x,
        y: origin.y,
        width: size.width,
        height: size.height,
      });
      setServerUrl(parsed.serverUrl);
      setPairingCode(parsed.code);
      void executePairing(parsed.serverUrl, parsed.code);
    },
    [scanLocked, executePairing],
  );

  const handleManualSubmit = useCallback(async () => {
    if (inFlightRef.current) return;
    inFlightRef.current = true;
    setSubmitting(true);
    setErrorMessage(null);
    try {
      if (manualMethod === "code") {
        await pairWithCode(serverUrl, pairingCode);
      } else {
        await signInWithPassword(serverUrl, email, password);
      }
    } catch (error) {
      setErrorMessage(
        error instanceof Error ? error.message : "Could not connect.",
      );
    } finally {
      inFlightRef.current = false;
      setSubmitting(false);
    }
  }, [
    manualMethod,
    pairWithCode,
    signInWithPassword,
    serverUrl,
    pairingCode,
    email,
    password,
  ]);

  const switchMode = useCallback((next: SetupMode) => {
    setMode(next);
    setErrorMessage(null);
    if (next === "qr") {
      setScanLocked(false);
    }
  }, []);

  const connectManuallyButton = (
    <Pressable
      accessibilityRole="button"
      onPress={() => switchMode("manual")}
      className="min-h-11 items-center justify-center active:opacity-75"
    >
      <Text className="font-sans-medium text-sm text-foreground">
        Connect manually
      </Text>
    </Pressable>
  );

  return (
    <SafeAreaView
      className="flex-1 bg-background"
      // The setup panel fills the bottom edge in QR mode and pads its own inset.
      edges={mode === "qr" ? ["top"] : ["top", "bottom"]}
    >
      <KeyboardAvoidingView
        className="flex-1"
        behavior={Platform.OS === "ios" ? "padding" : undefined}
      >
        <ScrollView
          className="flex-1"
          contentContainerClassName={`flex-grow px-5 pt-3 ${mode === "qr" ? "pb-4" : "pb-8"}`}
          keyboardShouldPersistTaps="handled"
          showsVerticalScrollIndicator={false}
          // The scanner fits one screen. Only the manual form scrolls, for the keyboard.
          scrollEnabled={mode === "manual"}
        >
          <VStack space="lg" className="flex-1">
            {/* Brand & short instruction */}
            <VStack space="sm" className="pt-2">
              <HStack className="items-center justify-between">
                <BrandLogo size={25} style={{ lineHeight: 32 }} />
                {devAutolinkEnabled ? (
                  devAutolinkActive ? (
                    <HStack className="items-center gap-2">
                      <ActivityIndicator
                        size="small"
                        color={themeColors.mutedForeground}
                      />
                      <Text className="font-mono text-[11px] text-muted-foreground">
                        Auto-linking
                      </Text>
                    </HStack>
                  ) : (
                    <Pressable
                      accessibilityRole="button"
                      onPress={() => {
                        setErrorMessage(null);
                        void triggerDevAutolink().catch((err: unknown) => {
                          setErrorMessage(
                            err instanceof Error
                              ? err.message
                              : "Auto-link failed.",
                          );
                        });
                      }}
                      className="active:opacity-70"
                    >
                      <Text className="font-mono text-[11px] text-muted-foreground underline">
                        Auto-link
                      </Text>
                    </Pressable>
                  )
                ) : null}
              </HStack>
              <PageTitle className="pt-5">
                {mode === "qr" ? "Scan to connect" : "Connect to server"}
              </PageTitle>
              <Text className="text-sm leading-5 text-muted-foreground">
                {mode === "qr"
                  ? "Find the QR code on your Mobius dashboard."
                  : "Connect to your server with a pairing code or sign in."}
              </Text>
            </VStack>

            {/* Error Banner */}
            {errorMessage ? (
              <HStack className="items-center gap-2.5 rounded-xl border border-destructive/40 bg-destructive/10 px-3.5 py-2.5">
                <AlertCircle
                  color={themeColors.destructive}
                  size={16}
                  strokeWidth={2}
                />
                <Text className="flex-1 text-xs text-foreground">
                  {errorMessage}
                </Text>
              </HStack>
            ) : null}

            {/* Primary QR Scanner View */}
            {mode === "qr" ? (
              <VStack space="md" className="flex-1">
                {!permission ? (
                  <SquareFit footer={connectManuallyButton}>
                    <Box className="flex-1 items-center justify-center rounded-xl border border-border bg-card">
                      <ActivityIndicator color={themeColors.foreground} />
                    </Box>
                  </SquareFit>
                ) : !permission.granted ? (
                  <VStack className="items-center justify-center gap-3 border-y border-border py-8">
                    <Box className="h-10 w-10 items-center justify-center">
                      <Camera
                        color={themeColors.foreground}
                        size={22}
                        strokeWidth={1.75}
                      />
                    </Box>
                    <Text className="text-center font-sans-semibold text-base text-foreground">
                      Allow camera access to scan
                    </Text>
                    <Pressable
                      accessibilityRole="button"
                      onPress={() =>
                        void (permission.canAskAgain
                          ? requestPermission()
                          : Linking.openSettings())
                      }
                      className="mt-1 w-full items-center justify-center rounded-xl bg-primary px-4 py-3 active:opacity-85"
                    >
                      <Text className="font-sans-semibold text-sm text-primary-foreground">
                        {permission.canAskAgain
                          ? "Enable camera"
                          : "Open settings"}
                      </Text>
                    </Pressable>
                    {connectManuallyButton}
                  </VStack>
                ) : (
                  <SquareFit
                    footer={
                      <VStack space="sm">
                        {scanLocked && !submitting ? (
                          <Pressable
                            accessibilityRole="button"
                            onPress={() => {
                              setErrorMessage(null);
                              setScanLocked(false);
                            }}
                            className="flex-row items-center justify-center gap-2 rounded-xl border border-border bg-card py-3 active:opacity-80"
                          >
                            <RefreshCw
                              color={themeColors.foreground}
                              size={15}
                              strokeWidth={2}
                            />
                            <Text className="font-sans-medium text-sm text-foreground">
                              Scan again
                            </Text>
                          </Pressable>
                        ) : null}
                        {connectManuallyButton}
                      </VStack>
                    }
                  >
                    <View className="relative flex-1 overflow-hidden rounded-xl border border-border bg-card">
                      <CameraView
                        style={{ flex: 1 }}
                        facing="back"
                        barcodeScannerSettings={{ barcodeTypes: ["qr"] }}
                        onBarcodeScanned={
                          scanLocked ? undefined : handleBarcodeScanned
                        }
                      />

                      <ScannerFrame
                        locked={scanLocked}
                        target={scanLocked ? scanTarget : null}
                      />

                      {submitting ? (
                        <View className="absolute bottom-4 flex-row items-center gap-2 self-center rounded-full bg-black/75 px-4 py-2">
                          <ActivityIndicator
                            size="small"
                            color={themeColors.foreground}
                          />
                          <Text className="font-sans-semibold text-sm text-foreground">
                            Pairing...
                          </Text>
                        </View>
                      ) : null}
                    </View>
                  </SquareFit>
                )}
              </VStack>
            ) : (
              <VStack space="md">
                <VStack className="gap-4">
                  <VStack space="xs">
                    <Text className="font-sans-medium text-[13px] text-foreground">
                      Server URL
                    </Text>
                    <TextInput
                      accessibilityLabel="Server URL"
                      value={serverUrl}
                      onChangeText={setServerUrl}
                      placeholder="http://192.168.1.10:8080"
                      placeholderTextColor={themeColors.mutedForeground}
                      autoCapitalize="none"
                      autoCorrect={false}
                      keyboardType="url"
                      returnKeyType="next"
                      editable={!submitting}
                      style={{
                        ...inputBaseStyle,
                        fontFamily: fontFamilies.mono,
                        fontSize: 13,
                      }}
                    />
                  </VStack>

                  <SegmentedControl<ManualMethod>
                    options={[
                      { id: "code", label: "Pairing code" },
                      { id: "credentials", label: "Email & password" },
                    ]}
                    value={manualMethod}
                    onChange={(method) => {
                      setManualMethod(method);
                      setErrorMessage(null);
                    }}
                  />

                  {manualMethod === "code" ? (
                    <VStack space="xs">
                      <Text className="font-sans-medium text-[13px] text-foreground">
                        Pairing code
                      </Text>
                      <TextInput
                        accessibilityLabel="Pairing code"
                        value={pairingCode}
                        onChangeText={(text) =>
                          setPairingCode(text.toUpperCase())
                        }
                        placeholder="ABCD-EFGH"
                        placeholderTextColor={themeColors.mutedForeground}
                        autoCapitalize="characters"
                        autoCorrect={false}
                        maxLength={12}
                        returnKeyType="go"
                        onSubmitEditing={() => void handleManualSubmit()}
                        editable={!submitting}
                        style={{
                          ...inputBaseStyle,
                          fontFamily: fontFamilies.monoSemibold,
                          fontSize: 15,
                          letterSpacing: 1.5,
                        }}
                      />
                    </VStack>
                  ) : (
                    <VStack space="sm">
                      <VStack space="xs">
                        <Text className="font-sans-medium text-[13px] text-foreground">
                          Email
                        </Text>
                        <TextInput
                          accessibilityLabel="Email"
                          value={email}
                          onChangeText={setEmail}
                          placeholder="you@example.com"
                          placeholderTextColor={themeColors.mutedForeground}
                          autoCapitalize="none"
                          autoCorrect={false}
                          keyboardType="email-address"
                          textContentType="emailAddress"
                          returnKeyType="next"
                          editable={!submitting}
                          style={{
                            ...inputBaseStyle,
                            fontFamily: fontFamilies.sans,
                          }}
                        />
                      </VStack>

                      <VStack space="xs">
                        <Text className="font-sans-medium text-[13px] text-foreground">
                          Password
                        </Text>
                        <TextInput
                          accessibilityLabel="Password"
                          value={password}
                          onChangeText={setPassword}
                          placeholder="••••••••"
                          placeholderTextColor={themeColors.mutedForeground}
                          secureTextEntry
                          autoCapitalize="none"
                          autoCorrect={false}
                          textContentType="password"
                          returnKeyType="go"
                          onSubmitEditing={() => void handleManualSubmit()}
                          editable={!submitting}
                          style={{
                            ...inputBaseStyle,
                            fontFamily: fontFamilies.sans,
                          }}
                        />
                      </VStack>
                    </VStack>
                  )}

                  <Pressable
                    accessibilityRole="button"
                    onPress={() => void handleManualSubmit()}
                    disabled={submitting}
                    className={`mt-1 flex-row items-center justify-center gap-2 rounded-xl bg-primary py-3 ${
                      submitting ? "opacity-70" : "active:opacity-85"
                    }`}
                  >
                    {submitting ? (
                      <ActivityIndicator
                        size="small"
                        color={themeColors.primaryForeground}
                      />
                    ) : null}
                    <Text className="font-sans-semibold text-sm text-primary-foreground">
                      {submitting
                        ? "Connecting..."
                        : manualMethod === "code"
                          ? "Pair device"
                          : "Sign in"}
                    </Text>
                  </Pressable>
                </VStack>

                <Pressable
                  accessibilityRole="button"
                  onPress={() => switchMode("qr")}
                  className="flex-row items-center justify-center gap-1.5 py-3 active:opacity-75"
                >
                  <ArrowLeft
                    color={themeColors.mutedForeground}
                    size={14}
                    strokeWidth={2}
                  />
                  <Text className="font-sans-medium text-xs text-muted-foreground">
                    Back to QR scanner
                  </Text>
                </Pressable>
              </VStack>
            )}
          </VStack>
        </ScrollView>
        {mode === "qr" ? <ServerSetupCard /> : null}
      </KeyboardAvoidingView>
    </SafeAreaView>
  );
}
