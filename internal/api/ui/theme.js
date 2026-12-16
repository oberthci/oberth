// Resolve the palette before loading styles, including when storage is denied.
const themes = ["dark", "light"];
let themeChoice = null;
try {
 if (localStorage.getItem("oberth.token")) document.documentElement.dataset.uiAuthPending = "";
 const saved = localStorage.getItem("oberth.theme");
 if (themes.includes(saved)) themeChoice = saved;
} catch {}
function paintTheme() {
 const value = themeChoice || "light";
 document.documentElement.dataset.theme = value;
 document.querySelector('meta[name="theme-color"]').content = value === "dark" ? "#191a21" : "#282a36";
 const button = document.querySelector("#theme");
 if (button) { button.setAttribute("aria-label", "Theme: " + value); button.setAttribute("title", "Theme: " + value); }
 document.dispatchEvent(new Event("themechange"));
}
function theme(value) {
 themeChoice = value;
 try { localStorage.setItem("oberth.theme", value); } catch {}
 paintTheme();
}
paintTheme();
