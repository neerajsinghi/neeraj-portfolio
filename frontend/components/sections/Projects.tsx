import GithubStrip from "../GithubStrip";
import { PROJECTS } from "../../lib/profile";

export default function Projects() {
  return (
    <section className="wrap sec" id="projects">
      <div className="sec-head">
        <h2>Projects</h2>
      </div>
      <div className="sec-body">
      <div className="projects">
        {PROJECTS.map((p) => (
          <div className="card" key={p.name}>
            <div className="ptag">{p.tag}</div>
            <h3>
              {p.repo ? (
                <a href={p.repo} target="_blank" rel="noopener noreferrer">
                  {p.name}
                  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" aria-hidden="true">
                    <path d="M7 17 17 7M9 7h8v8" />
                  </svg>
                </a>
              ) : (
                p.name
              )}
            </h3>
            <p>{p.desc}</p>
            <div className="st">
              {p.stack.map((s) => (
                <span key={s}>{s}</span>
              ))}
            </div>
          </div>
        ))}
      </div>
      <GithubStrip />
      </div>
    </section>
  );
}
