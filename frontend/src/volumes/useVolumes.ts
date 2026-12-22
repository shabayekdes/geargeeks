import { useCallback, useEffect, useRef, useState } from "react";
import * as VolumeService from "../../bindings/github.com/shabayekdes/geargeeks/internal/app/volumeservice";
import type { VolumeOverview } from "../../bindings/github.com/shabayekdes/geargeeks/internal/contracts/models";
import {
  emptyVolumeOverview,
  formatVolumeError,
  normalizeVolumeOverview,
} from "./format";

export interface VolumesSessionState {
  overview: VolumeOverview;
  loading: boolean;
  refreshing: boolean;
  hasLoaded: boolean;
  error: string;
  refreshVolumes: () => Promise<void>;
  dismissError: () => void;
}

export function useVolumes(): VolumesSessionState {
  const [overview, setOverview] = useState<VolumeOverview>(emptyVolumeOverview);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [hasLoaded, setHasLoaded] = useState(false);
  const [error, setError] = useState("");

  const mountedRef = useRef(true);
  const requestSeqRef = useRef(0);
  const inFlightRef = useRef(false);

  const dismissError = useCallback(() => {
    setError("");
  }, []);

  const fetchVolumes = useCallback(async (isInitial: boolean) => {
    if (!isInitial && inFlightRef.current) {
      return;
    }
    inFlightRef.current = true;
    const seq = ++requestSeqRef.current;
    if (isInitial) {
      setLoading(true);
    } else {
      setRefreshing(true);
    }

    try {
      const raw = await VolumeService.ListVolumes();
      if (!mountedRef.current || seq !== requestSeqRef.current) {
        return;
      }
      setOverview(normalizeVolumeOverview(raw));
      setHasLoaded(true);
      setError("");
    } catch (err) {
      if (!mountedRef.current || seq !== requestSeqRef.current) {
        return;
      }
      setError(formatVolumeError(err));
    } finally {
      if (seq === requestSeqRef.current) {
        inFlightRef.current = false;
      }
      if (mountedRef.current && seq === requestSeqRef.current) {
        setLoading(false);
        setRefreshing(false);
      }
    }
  }, []);

  const refreshVolumes = useCallback(async () => {
    await fetchVolumes(false);
  }, [fetchVolumes]);

  useEffect(() => {
    mountedRef.current = true;
    void fetchVolumes(true);
    return () => {
      mountedRef.current = false;
    };
  }, [fetchVolumes]);

  return {
    overview,
    loading,
    refreshing,
    hasLoaded,
    error,
    refreshVolumes,
    dismissError,
  };
}
