import { useLocalSearchParams } from "expo-router";
import React from "react";

import { SessionScreen } from "@/features/sessions/session-screen";

export default function SessionRoute() {
  const { sessionId } = useLocalSearchParams<{ sessionId?: string }>();
  const id = sessionId ?? "";
  return <SessionScreen key={id} sessionId={id} />;
}
