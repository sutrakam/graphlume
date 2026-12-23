function* ids() {
  yield 1;
}

async function* pages() {
  yield* ids();
}
