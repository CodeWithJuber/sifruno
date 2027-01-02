// A download from a menu item or after a request, where no link was pressed:
// the browser streams the file to disk. An empty name takes the server's.
export function saveFile(url: string, name: string) {
  const link = document.createElement("a");
  link.href = url;
  link.download = name;
  link.click();
}
