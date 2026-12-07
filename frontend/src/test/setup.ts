import '@testing-library/jest-dom/vitest'

// jsdom has no pointer capture or scrolling, which the Radix select asks for when it opens.
if (typeof Element !== 'undefined') {
  Element.prototype.hasPointerCapture ??= () => false
  Element.prototype.releasePointerCapture ??= () => {}
  Element.prototype.scrollIntoView ??= () => {}
}
