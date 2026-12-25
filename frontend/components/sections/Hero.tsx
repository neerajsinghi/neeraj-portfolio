import AgentConsole from "../AgentConsole";
import { LINKS } from "../../lib/profile";

export default function Hero() {
  return (
    <section className="wrap hero" id="top">
      <div>
        <h1>
          Neeraj Singhi
          <span className="h1-role">Senior Golang developer &amp; backend lead.</span>
        </h1>
        <p className="role">
          Senior and lead backend engineer with 10+ years shipping production Go services, Node.js and TypeScript
          APIs, and containerized systems on AWS. Now leading AI and RAG work.
        </p>
        <p className="lede">
          From license enforcement and tamper detection at Dell to an AI-enabled marketplace today. Ask the agent
          about my work, published blogs, and engineering services. It retrieves live, grounded data from a Go backend.
        </p>
        <div className="cta">
          <a className="btn primary" href="#agent">
            Ask my AI agent
          </a>
          <a className="btn" href="/Neeraj_Singhi_Resume.pdf" download>
            Download résumé
          </a>
          <a className="tlink" href={LINKS.github} target="_blank" rel="noopener noreferrer">
            GitHub
          </a>
          <a className="tlink" href={LINKS.linkedin} target="_blank" rel="noopener noreferrer">
            LinkedIn
          </a>
        </div>
      </div>

      <AgentConsole />
    </section>
  );
}
