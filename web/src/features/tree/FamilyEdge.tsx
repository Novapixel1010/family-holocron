import { memo } from "react";
import { BaseEdge, getSmoothStepPath, getStraightPath, type Edge, type EdgeProps } from "@xyflow/react";
import type { FlowEdgeData } from "./graph";

type FamilyFlowEdge = Edge<FlowEdgeData, "family">;

/**
 * Tree line. Routing comes from the layout template; for stepped lines the horizontal
 * run sits on the edge's track (see assignTracks), so overlapping families' lines are
 * drawn at different heights instead of on top of one another.
 */
export const FamilyEdge = memo(function FamilyEdge({ id, sourceX, sourceY, targetX, targetY, sourcePosition, targetPosition, data, style }: EdgeProps<FamilyFlowEdge>) {
  const routing = data?.routing ?? "smoothstep";
  if (routing === "straight") {
    const [path] = getStraightPath({ sourceX, sourceY, targetX, targetY });
    return <BaseEdge id={id} path={path} style={style} />;
  }
  const tracks = Math.max(1, data?.tracks ?? 1);
  const track = Math.min(data?.track ?? 0, tracks - 1);
  const centerY = sourceY + ((targetY - sourceY) * (track + 1)) / (tracks + 1);
  const [path] = getSmoothStepPath({
    sourceX, sourceY, sourcePosition, targetX, targetY, targetPosition, centerY, borderRadius: routing === "step" ? 0 : 8,
  });
  return <BaseEdge id={id} path={path} style={style} />;
});
