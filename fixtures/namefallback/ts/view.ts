// A free function and a method share the name `render`.
export function render(html: string): string { // def ts.render
  return html;
}

export class Logger { // def ts.Logger
  // A method that wraps the runtime's function of the same name.
  log(message: string): void { // def ts.Logger.log
    console.log(message); // cap log -> ts.Logger.log
  }
}

export class View { // def ts.View
  render(): string { // def ts.View.render
    return "";
  }
  show(): string {
    return this.render(); // cap render -> ts.render; bind render -> ts.View.render
  }
}
