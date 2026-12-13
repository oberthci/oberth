// Resolve the palette before loading styles, including when storage is denied.
const themes = ["dark", "light"], themeMedia = matchMedia("(prefers-color-scheme: dark)");
let themeChoice = null;
try {
 const saved = localStorage.getItem("oberth.theme");
 if (themes.includes(saved)) themeChoice = saved;
} catch {}
function paintTheme() {
 const value = themeChoice || (themeMedia.matches ? "dark" : "light");
 document.documentElement.dataset.theme = value;
 const button = document.querySelector("#theme");
 if (button) button.textContent = "Theme: " + value;
 document.dispatchEvent(new Event("themechange"));
}
function theme(value) {
 themeChoice = value;
 try { localStorage.setItem("oberth.theme", value); } catch {}
 paintTheme();
}
themeMedia.addEventListener("change", () => { if (!themeChoice) paintTheme(); });
paintTheme();
