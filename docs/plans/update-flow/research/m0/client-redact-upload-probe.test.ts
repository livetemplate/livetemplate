import { UploadHandler } from "../upload/upload-handler";
it("F: proxied upload lvt-upload-with field", () => {
  document.body.innerHTML = `<form><input type="file" lvt-upload="doc"><input name="ssn" lvt-upload-with data-lvt-redact="ssn" value="SECRET-111"></form>`;
  const h = new UploadHandler(() => {}, {} as any);
  const fd = new FormData();
  (h as any).appendFormFields(fd, { sourceInput: document.querySelector("input[type=file]") });
  console.log("F", JSON.stringify(Array.from(fd.entries())));
});
