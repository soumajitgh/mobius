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

import { BrandLogo } from "@/components/brand-logo";
import { Box } from "@/components/ui/box";
import { HStack } from "@/components/ui/hstack";
import { Text } from "@/components/ui/text";
import { VStack } from "@/components/ui/vstack";
import { useAuth } from "@/core/auth/auth-context";
import { parsePairingPayload } from "@/core/auth/pairing";
import { fontFamilies, themeColors } from "@/core/theme/tokens";

type SetupMode = "qr" | "manual";
type ManualMethod = "code" | "credentials";

const inputBaseStyle = {
  color: themeColors.foreground,
  backgroundColor: themeColors.background,
  borderColor: themeColors.input,
  borderWidth: 1,
  borderRadius: 10,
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

  const [serverUrl, setServerUrl] = useState(
    () => process.env.EXPO_PUBLIC_API_URL?.trim() ?? "",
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
        setErrorMessage("Invalid Mobius QR code.");
        return;
      }
      setScanLocked(true);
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

  return (
    <SafeAreaView className="flex-1 bg-background" edges={["top", "bottom"]}>
      <KeyboardAvoidingView
        className="flex-1"
        behavior={Platform.OS === "ios" ? "padding" : undefined}
      >
        <ScrollView
          className="flex-1"
          contentContainerClassName="flex-grow px-5 pt-6 pb-8"
          keyboardShouldPersistTaps="handled"
          showsVerticalScrollIndicator={false}
        >
          <VStack space="lg">
            {/* Brand & short instruction */}
            <VStack space="xs" className="pt-2">
              <HStack className="items-center justify-between">
                <BrandLogo size={38} />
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
              <Text className="text-sm text-muted-foreground">
                {mode === "qr"
                  ? "Scan the QR code in your dashboard sidebar to pair."
                  : "Enter your server URL and pairing code or credentials."}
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
              <VStack space="md">
                {!permission ? (
                  <Box className="aspect-square w-full items-center justify-center rounded-2xl border border-border bg-card">
                    <ActivityIndicator color={themeColors.foreground} />
                  </Box>
                ) : !permission.granted ? (
                  <Box className="items-center justify-center gap-4 rounded-2xl border border-dashed border-border bg-card/60 px-6 py-12">
                    <Box className="h-12 w-12 items-center justify-center rounded-full border border-border bg-secondary">
                      <Camera
                        color={themeColors.foreground}
                        size={22}
                        strokeWidth={1.75}
                      />
                    </Box>
                    <Text className="font-sans-semibold text-base text-foreground">
                      Camera access needed
                    </Text>
                    <Pressable
                      onPress={() =>
                        void (permission.canAskAgain
                          ? requestPermission()
                          : Linking.openSettings())
                      }
                      className="mt-1 w-full items-center justify-center rounded-lg bg-primary px-4 py-3 active:opacity-85"
                    >
                      <Text className="font-sans-semibold text-sm text-primary-foreground">
                        {permission.canAskAgain
                          ? "Enable Camera"
                          : "Open Settings"}
                      </Text>
                    </Pressable>
                    <Pressable
                      onPress={() => switchMode("manual")}
                      className="py-1"
                    >
                      <Text className="text-center text-xs text-muted-foreground">
                        Can&apos;t scan QR?{" "}
                        <Text className="font-sans-medium text-foreground underline">
                          Connect manually
                        </Text>
                      </Text>
                    </Pressable>
                  </Box>
                ) : (
                  <VStack space="md">
                    <View className="relative aspect-square w-full overflow-hidden rounded-2xl border border-border bg-card">
                      <CameraView
                        style={{ flex: 1 }}
                        facing="back"
                        barcodeScannerSettings={{ barcodeTypes: ["qr"] }}
                        onBarcodeScanned={
                          scanLocked ? undefined : handleBarcodeScanned
                        }
                      />

                      <View
                        pointerEvents="none"
                        className="absolute inset-0 items-center justify-center"
                      >
                        <View className="h-56 w-56">
                          <View className="absolute top-0 left-0 h-7 w-7 rounded-tl-xl border-t-[3px] border-l-[3px] border-white/90" />
                          <View className="absolute top-0 right-0 h-7 w-7 rounded-tr-xl border-t-[3px] border-r-[3px] border-white/90" />
                          <View className="absolute bottom-0 left-0 h-7 w-7 rounded-bl-xl border-b-[3px] border-l-[3px] border-white/90" />
                          <View className="absolute right-0 bottom-0 h-7 w-7 rounded-br-xl border-r-[3px] border-b-[3px] border-white/90" />
                        </View>
                      </View>

                      {submitting ? (
                        <View className="absolute inset-0 items-center justify-center gap-3 bg-black/75">
                          <ActivityIndicator
                            size="large"
                            color={themeColors.foreground}
                          />
                          <Text className="font-sans-medium text-sm text-foreground">
                            Pairing...
                          </Text>
                        </View>
                      ) : null}
                    </View>

                    {scanLocked && !submitting ? (
                      <Pressable
                        onPress={() => {
                          setErrorMessage(null);
                          setScanLocked(false);
                        }}
                        className="flex-row items-center justify-center gap-2 rounded-lg border border-border bg-card py-3 active:opacity-80"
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

                    <Pressable
                      onPress={() => switchMode("manual")}
                      className="items-center py-2 active:opacity-75"
                    >
                      <Text className="text-center text-xs text-muted-foreground">
                        Can&apos;t scan QR?{" "}
                        <Text className="font-sans-medium text-foreground underline">
                          Connect manually
                        </Text>
                      </Text>
                    </Pressable>
                  </VStack>
                )}
              </VStack>
            ) : (
              /* Fallback Manual Pairing View */
              <VStack space="md">
                <VStack
                  className="rounded-2xl border border-border bg-card p-4"
                  space="md"
                >
                  <VStack space="xs">
                    <Text className="font-sans-medium text-xs text-foreground">
                      Server URL
                    </Text>
                    <TextInput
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

                  <HStack className="rounded-lg border border-border bg-background p-1">
                    <Pressable
                      onPress={() => {
                        setManualMethod("code");
                        setErrorMessage(null);
                      }}
                      className={`flex-1 items-center rounded-md py-1.5 ${
                        manualMethod === "code" ? "bg-secondary" : ""
                      }`}
                    >
                      <Text
                        className={`font-sans-medium text-xs ${
                          manualMethod === "code"
                            ? "text-foreground"
                            : "text-muted-foreground"
                        }`}
                      >
                        Pairing Code
                      </Text>
                    </Pressable>
                    <Pressable
                      onPress={() => {
                        setManualMethod("credentials");
                        setErrorMessage(null);
                      }}
                      className={`flex-1 items-center rounded-md py-1.5 ${
                        manualMethod === "credentials" ? "bg-secondary" : ""
                      }`}
                    >
                      <Text
                        className={`font-sans-medium text-xs ${
                          manualMethod === "credentials"
                            ? "text-foreground"
                            : "text-muted-foreground"
                        }`}
                      >
                        Email & Password
                      </Text>
                    </Pressable>
                  </HStack>

                  {manualMethod === "code" ? (
                    <VStack space="xs">
                      <Text className="font-sans-medium text-xs text-foreground">
                        Pairing Code
                      </Text>
                      <TextInput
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
                        <Text className="font-sans-medium text-xs text-foreground">
                          Email
                        </Text>
                        <TextInput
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
                        <Text className="font-sans-medium text-xs text-foreground">
                          Password
                        </Text>
                        <TextInput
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
                    onPress={() => void handleManualSubmit()}
                    disabled={submitting}
                    className={`mt-1 flex-row items-center justify-center gap-2 rounded-lg bg-primary py-3 ${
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
                          ? "Pair Device"
                          : "Sign In"}
                    </Text>
                  </Pressable>
                </VStack>

                <Pressable
                  onPress={() => switchMode("qr")}
                  className="flex-row items-center justify-center gap-1.5 py-2 active:opacity-75"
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
      </KeyboardAvoidingView>
    </SafeAreaView>
  );
}
