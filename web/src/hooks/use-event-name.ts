import { useTranslation } from "react-i18next";

// useEventName names an event in the console's language; ward may add
// types that it has no name for, which show as they are.
export function useEventName() {
  const { t, i18n } = useTranslation();
  return (type: string) => (i18n.exists(`events.types.${type}`) ? t(`events.types.${type}` as "events.types.signed_in") : type);
}
