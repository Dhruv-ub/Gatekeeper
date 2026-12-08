/** @type {import('tailwindcss').Config} */
export default {
  content: ["./index.html", "./src/**/*.{ts,tsx}"],
  theme: {
    extend: {
      fontFamily: {
        sans: ["DM Sans", "sans-serif"],
        display: ["Manrope", "sans-serif"],
      },
      colors: {
        ink: "#17221f",
        muted: "#77817c",
        canvas: "#f6f7f4",
        line: "#e7eae5",
        forest: "#153e32",
        lime: "#d9f36a",
      },
      boxShadow: {
        card: "0 2px 8px rgba(24, 42, 34, 0.035), 0 16px 40px rgba(24, 42, 34, 0.035)",
      },
    },
  },
  plugins: [],
};
