import { useLocalSearchParams } from "expo-router";

import { SessionScreen } from "@/features/sessions";

export default function SessionRoute() {
  const { sessionId } = useLocalSearchParams<{ sessionId?: string }>();
  const id = sessionId ?? "";
  return <SessionScreen key={id} sessionId={id} />;
}
