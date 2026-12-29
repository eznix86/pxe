const help = document.querySelector(".help");
const hide = document.getElementById("hide");
hide.addEventListener("click", () => {
  const hidden = help.classList.toggle("alone");
  hide.setAttribute("aria-expanded", String(!hidden));
  hide.querySelector("span").textContent = hidden ? "Show" : "Hide";
});
document.getElementById("back").addEventListener("click", () => history.back());
document.getElementById("forward").addEventListener("click", () => history.forward());
