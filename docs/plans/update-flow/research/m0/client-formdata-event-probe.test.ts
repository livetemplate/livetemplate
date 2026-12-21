it("G: jsdom fires formdata on new FormData(form)", () => {
  document.body.innerHTML = `<form id="f"><input name="ssn" value="S"></form><input form="f" name="out" value="O">`;
  let fired = 0;
  document.addEventListener("formdata", (e: any) => { fired++; e.formData.set("ssn", "X"); }, true);
  const fd = new FormData(document.querySelector("form")!);
  console.log("G fired=" + fired + " entries=" + JSON.stringify(Array.from(fd.entries())));
});
