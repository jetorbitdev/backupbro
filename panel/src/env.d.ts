// Text imports (`with { type: "text" }`) are embedded into the compiled binary.
declare module "*.css" {
  const content: string;
  export default content;
}
