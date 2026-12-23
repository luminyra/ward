import type { ReactNode } from "react";

// PassPage is a page before the console. It looks as ward's own login page
// does, which is where these pages lead: the window is a ticket, its words on
// the blue body and the drawing on the stub.
export function PassPage({ title, children }: { title: string; children: ReactNode }) {
  return (
    <div className="grid min-h-svh bg-[light-dark(#163a9e,#070c1b)] p-3 text-white md:p-5">
      <title>{`${title} · ward`}</title>
      <main className="ticket grid overflow-hidden rounded-3xl bg-[light-dark(#2558e8,#14214a)] [--notch:16px] [--stub:54%] max-md:mask-none max-md:grid-rows-[12.5rem_1fr] md:grid-cols-[var(--stub)_1fr]">
        <div className="flex flex-col items-start gap-7 self-center px-6 py-8 max-md:self-start md:mx-auto md:w-full md:max-w-md md:px-9">{children}</div>
        <div className="drawing grid items-center overflow-hidden border-dashed border-[light-dark(#2558e8,#14214a)] max-md:row-start-1 max-md:justify-items-center max-md:border-b-3 md:border-l-3">
          <img src={`${import.meta.env.BASE_URL}cover.webp`} alt="" width={640} height={480} className="max-md:h-56 max-md:w-auto md:w-full" />
        </div>
      </main>
    </div>
  );
}

// PassButton is what a PassPage asks to press, in the drawing's apricot.
export const passButton = "h-13 w-full rounded-xl bg-[#ffd27a] text-base font-semibold text-[#14214a] hover:bg-[#ffe0a3] focus-visible:ring-white disabled:bg-[#ffd27a] disabled:text-[#14214a] disabled:opacity-70";
