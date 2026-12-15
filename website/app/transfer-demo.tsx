export function TransferDemo() {
  return <figure className="recording" id="transfer-demo">
    <video controls playsInline preload="none" poster="/transfer/native.webp"
      aria-label="One TypeScript test on Android, iOS and Chromium" aria-describedby="transfer-caption">
      <source src="/transfer/native.webm" type="video/webm" />
      <source src="/transfer/native.mp4" type="video/mp4" />
      <track kind="captions" src="/transfer/native.en.vtt" srcLang="en" label="English" />
    </video>
    <figcaption id="transfer-caption">
      <strong>28 seconds</strong> · Watch 9lives check a simulated $5 transfer before and after we break the receipts.
      {' '}We synced the recordings by test step.{' '}
      <a href="https://youtu.be/w33YLAvL3wc" rel="noreferrer">Watch on YouTube ↗</a>
    </figcaption>
  </figure>;
}
