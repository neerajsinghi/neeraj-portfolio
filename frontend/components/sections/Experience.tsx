import { EXPERIENCE } from "../../lib/profile";

export default function Experience() {
  return (
    <section className="wrap sec" id="work">
      <div className="sec-head">
        <h2>Experience</h2>
      </div>
      <div className="tl">
        {EXPERIENCE.map((j, i) => (
          <div className={"job" + (j.dim ? " dim" : "")} key={i}>
            <div className="when">{j.when}</div>
            <div>
            <h3>{j.role}</h3>
            <div className="co">{j.co}</div>
            <ul>
              {j.pts.map((p, k) => (
                <li key={k}>{p}</li>
              ))}
            </ul>
            </div>
          </div>
        ))}
      </div>
    </section>
  );
}
