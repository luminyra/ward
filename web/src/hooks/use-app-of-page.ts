import { useHostApp } from "@luminyra/console/embed";
import { useLocation, useNavigate, useParams } from "@tanstack/react-router";

// useAppOfPage ties the app of the open page to the one picked in the page
// this console is embedded in, and says whether they agree: the page is shown
// once they do. Where the console stands alone, always. As the switcher does,
// it stays on the same page of another app, or on its list when an item of it
// is open. With every app picked, there is the list of them. The pages outside
// an app are of ward as a whole.
export function useAppOfPage(): boolean {
  const { app } = useParams({ strict: false });
  const page = useLocation({ select: (l) => l.pathname.split("/")[3] });
  const navigate = useNavigate();
  return useHostApp(app ?? null, (next) => void navigate({ to: (next ? `/apps/${next}/${page ?? "users"}` : "/apps") as "/", replace: true }));
}
