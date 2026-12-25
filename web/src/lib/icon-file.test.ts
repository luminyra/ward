import assert from "node:assert/strict";
import { test } from "node:test";

import { fileProblem, sizeProblem } from "./icon-file.ts";

test("only images that ward takes are read, up to 2 MB", () => {
  assert.equal(fileProblem({ type: "image/png", size: 2 << 20 }), undefined);
  assert.equal(fileProblem({ type: "image/webp", size: 1 }), undefined);
  assert.equal(fileProblem({ type: "image/svg+xml", size: 1 }), "type");
  assert.equal(fileProblem({ type: "", size: 1 }), "type");
  assert.equal(fileProblem({ type: "image/jpeg", size: (2 << 20) + 1 }), "bytes");
});

test("an image is from 128 to 2048 pixels wide and high", () => {
  assert.equal(sizeProblem(128, 2048), undefined);
  assert.equal(sizeProblem(127, 500), "small");
  assert.equal(sizeProblem(500, 2049), "large");
});
