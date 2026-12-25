// What ward makes an icon of; it checks the file itself, whatever is said here.
export const iconTypes = ["image/png", "image/jpeg", "image/webp"];
const mostBytes = 2 << 20;
const leastSide = 128;
const mostSide = 2048;

export type IconProblem = "type" | "bytes" | "small" | "large" | "unreadable";

export function fileProblem(file: { type: string; size: number }): IconProblem | undefined {
  if (!iconTypes.includes(file.type)) return "type";
  if (file.size > mostBytes) return "bytes";
}

export function sizeProblem(width: number, height: number): IconProblem | undefined {
  if (Math.max(width, height) > mostSide) return "large";
  if (Math.min(width, height) < leastSide) return "small";
}

// readIcon returns the file as a data URL, which the console's CSP lets it
// show and whose end is what ward takes, or what is wrong with it.
export async function readIcon(file: File): Promise<{ url: string } | { problem: IconProblem }> {
  const problem = fileProblem(file);
  if (problem) return { problem };
  try {
    const url = await new Promise<string>((resolve, reject) => {
      const reader = new FileReader();
      reader.onload = () => resolve(reader.result as string);
      reader.onerror = () => reject(reader.error);
      reader.readAsDataURL(file);
    });
    const image = new Image();
    image.src = url;
    await image.decode();
    const wrong = sizeProblem(image.naturalWidth, image.naturalHeight);
    return wrong ? { problem: wrong } : { url };
  } catch {
    return { problem: "unreadable" };
  }
}
