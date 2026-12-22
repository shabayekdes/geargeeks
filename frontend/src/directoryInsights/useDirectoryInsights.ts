import { useCallback, useEffect, useRef, useState } from "react";
import * as DirectoryInsightsService from "../../bindings/github.com/shabayekdes/geargeeks/internal/app/directoryinsightsservice";
import type {
  DirectoryBreadcrumb,
  DirectoryChildItem,
  DirectorySummary,
} from "../../bindings/github.com/shabayekdes/geargeeks/internal/contracts/models";
import { isActiveStatus, isTerminalStatus } from "../scan/state";
import {
  DEFAULT_DIRECTORY_METRIC,
  DEFAULT_DIRECTORY_PAGE_SIZE,
  type DirectoryMetric,
  type NormalizedDirectoryResult,
  formatDirectoryError,
  normalizeDirectoryResult,
} from "./format";

const EMPTY_CHILDREN: DirectoryChildItem[] = [];
const EMPTY_ANCESTORS: DirectoryBreadcrumb[] = [];

interface ScopedDirectoryResultState {
  scanID: string;
  appliedPath: string;
  appliedMetric: DirectoryMetric;
  rootPath: string;
  status: string;
  partial: boolean;
  dedupState: string;
  directory: DirectorySummary;
  ancestors: DirectoryBreadcrumb[];
  children: DirectoryChildItem[];
  totalRetainedChildren: number;
  nextCursor: string;
  moreAvailable: boolean;
  directoryIndexTruncated: boolean;
}

interface ScopedPathState {
  scanID: string;
  path: string;
  navVersion: number;
}

interface ScopedErrorState {
  scanID: string;
  message: string;
}

interface ScopedLoadingState {
  scanID: string;
  loading: boolean;
  loadingMore: boolean;
}

export interface DirectoryInsightsState {
  currentPath: string;
  metric: DirectoryMetric;
  appliedMetric: DirectoryMetric;
  result: Omit<ScopedDirectoryResultState, "children" | "ancestors"> | null;
  ancestors: DirectoryBreadcrumb[];
  children: DirectoryChildItem[];
  loading: boolean;
  loadingMore: boolean;
  hasLoaded: boolean;
  canLoadMore: boolean;
  error: string;
  setMetric: (metric: DirectoryMetric) => void;
  navigateTo: (path: string) => void;
  navigateUp: () => void;
  loadFirstPage: () => Promise<void>;
  loadMore: () => Promise<void>;
  dismissError: () => void;
}

export function useDirectoryInsights(
  scanID: string,
  scanStatus: string,
  pageSize = DEFAULT_DIRECTORY_PAGE_SIZE
): DirectoryInsightsState {
  const [metric, setMetricState] = useState<DirectoryMetric>(DEFAULT_DIRECTORY_METRIC);
  const [pathState, setPathState] = useState<ScopedPathState>({
    scanID: "",
    path: "",
    navVersion: 0,
  });
  const [resultState, setResultState] = useState<ScopedDirectoryResultState | null>(null);
  const [errorState, setErrorState] = useState<ScopedErrorState | null>(null);
  const [loadingState, setLoadingState] = useState<ScopedLoadingState>({
    scanID: "",
    loading: false,
    loadingMore: false,
  });
  const [previewRequestedForScan, setPreviewRequestedForScan] = useState("");

  // Synchronous render-time scoping prevents single-frame leakage of prior-scan
  // paths, directory names, loading flags, or error alerts when ScanID changes.
  const currentPath = scanID && pathState.scanID === scanID ? pathState.path : "";
  const navVersion = scanID && pathState.scanID === scanID ? pathState.navVersion : 0;
  const scopedResult =
    scanID && resultState && resultState.scanID === scanID ? resultState : null;
  const scopedError =
    scanID && errorState && errorState.scanID === scanID ? errorState.message : "";
  const loading = Boolean(scanID && loadingState.scanID === scanID && loadingState.loading);
  const loadingMore = Boolean(
    scanID && loadingState.scanID === scanID && loadingState.loadingMore
  );

  const mountedRef = useRef(true);
  const requestSeqRef = useRef(0);
  const activeScanIDRef = useRef(scanID);
  const scanStatusRef = useRef(scanStatus);
  const currentPathRef = useRef(currentPath);
  const metricRef = useRef(metric);
  const resultStateRef = useRef(scopedResult);
  const inFlightFirstPageRef = useRef(false);
  const inFlightAppendRef = useRef(false);
  const suppressNextAutoFetchRef = useRef(false);

  activeScanIDRef.current = scanID;
  scanStatusRef.current = scanStatus;
  currentPathRef.current = currentPath;
  metricRef.current = metric;
  resultStateRef.current = scopedResult;

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      requestSeqRef.current += 1;
    };
  }, []);

  useEffect(() => {
    requestSeqRef.current += 1;
    inFlightFirstPageRef.current = false;
    inFlightAppendRef.current = false;
    suppressNextAutoFetchRef.current = false;
    setPathState({ scanID, path: "", navVersion: 0 });
    setResultState(null);
    setErrorState(null);
    setLoadingState({ scanID, loading: false, loadingMore: false });
    setPreviewRequestedForScan("");
  }, [scanID]);

  const executeQuery = useCallback(
    async (
      targetScanID: string,
      targetPath: string,
      targetMetric: DirectoryMetric,
      cursor: string,
      append: boolean
    ) => {
      if (!targetScanID) {
        return;
      }
      if (append && (inFlightAppendRef.current || inFlightFirstPageRef.current)) {
        return;
      }
      const seq = ++requestSeqRef.current;
      if (append) {
        inFlightAppendRef.current = true;
        setLoadingState({ scanID: targetScanID, loading: false, loadingMore: true });
      } else {
        inFlightFirstPageRef.current = true;
        inFlightAppendRef.current = false;
        setLoadingState({ scanID: targetScanID, loading: true, loadingMore: false });
      }

      try {
        const raw = await DirectoryInsightsService.QueryDirectory(targetScanID, {
          Path: targetPath,
          Metric: targetMetric,
          Cursor: cursor,
          Limit: pageSize,
        });
        if (
          !mountedRef.current ||
          seq !== requestSeqRef.current ||
          activeScanIDRef.current !== targetScanID ||
          currentPathRef.current !== targetPath ||
          metricRef.current !== targetMetric
        ) {
          return;
        }
        const normalized: NormalizedDirectoryResult = normalizeDirectoryResult(raw);
        if (normalized.ScanID !== targetScanID) {
          return;
        }
        setResultState((prev) => {
          const canAppend =
            append &&
            prev !== null &&
            prev.scanID === targetScanID &&
            prev.appliedPath === targetPath &&
            prev.appliedMetric === targetMetric;
          return {
            scanID: targetScanID,
            appliedPath: targetPath,
            appliedMetric: normalized.Metric,
            rootPath: normalized.RootPath,
            status: normalized.Status,
            partial: normalized.Partial,
            dedupState: normalized.DedupState,
            directory: normalized.Directory,
            ancestors: normalized.Ancestors,
            children: canAppend
              ? [...prev.children, ...normalized.Children]
              : normalized.Children,
            totalRetainedChildren: normalized.TotalRetainedChildren,
            nextCursor: normalized.NextCursor,
            moreAvailable: normalized.MoreAvailable,
            directoryIndexTruncated: normalized.DirectoryIndexTruncated,
          };
        });
        setErrorState(null);
      } catch (err) {
        if (
          !mountedRef.current ||
          seq !== requestSeqRef.current ||
          activeScanIDRef.current !== targetScanID ||
          currentPathRef.current !== targetPath ||
          metricRef.current !== targetMetric
        ) {
          return;
        }
        setErrorState({
          scanID: targetScanID,
          message: formatDirectoryError(err),
        });
      } finally {
        if (seq === requestSeqRef.current) {
          inFlightFirstPageRef.current = false;
          inFlightAppendRef.current = false;
        }
        if (mountedRef.current && seq === requestSeqRef.current) {
          setLoadingState({ scanID: targetScanID, loading: false, loadingMore: false });
        }
      }
    },
    [pageSize]
  );

  const isTerminal = Boolean(scanID) && isTerminalStatus(scanStatus);
  const isActivePreview =
    Boolean(scanID) && isActiveStatus(scanStatus) && previewRequestedForScan === scanID;

  useEffect(() => {
    if (!scanID) {
      return;
    }
    if (suppressNextAutoFetchRef.current) {
      suppressNextAutoFetchRef.current = false;
      return;
    }
    if (isTerminal || isActivePreview) {
      void executeQuery(scanID, currentPath, metric, "", false);
    }
  }, [scanID, isTerminal, isActivePreview, currentPath, navVersion, metric, executeQuery]);

  const setMetric = useCallback((nextMetric: DirectoryMetric) => {
    suppressNextAutoFetchRef.current = false;
    setMetricState(nextMetric);
  }, []);

  const navigateTo = useCallback(
    (nextPath: string) => {
      if (!scanID) {
        return;
      }
      suppressNextAutoFetchRef.current = false;
      setPathState((prev) => ({
        scanID,
        path: nextPath,
        navVersion: prev.scanID === scanID ? prev.navVersion + 1 : 1,
      }));
    },
    [scanID]
  );

  const navigateUp = useCallback(() => {
    const current = resultStateRef.current;
    if (!scanID || !current || !current.directory.ParentPath) {
      return;
    }
    suppressNextAutoFetchRef.current = false;
    const parentPath = current.directory.ParentPath;
    setPathState((prev) => ({
      scanID,
      path: parentPath,
      navVersion: prev.scanID === scanID ? prev.navVersion + 1 : 1,
    }));
  }, [scanID]);

  const loadFirstPage = useCallback(async () => {
    if (!scanID) {
      return;
    }
    if (isActiveStatus(scanStatus) && previewRequestedForScan !== scanID) {
      setPreviewRequestedForScan(scanID);
      return;
    }
    await executeQuery(scanID, currentPathRef.current, metricRef.current, "", false);
  }, [scanID, scanStatus, previewRequestedForScan, executeQuery]);

  const loadMore = useCallback(async () => {
    const current = resultStateRef.current;
    if (
      !scanID ||
      isActiveStatus(scanStatusRef.current) ||
      !current ||
      current.scanID !== scanID ||
      current.appliedPath !== currentPathRef.current ||
      current.appliedMetric !== metricRef.current ||
      !current.moreAvailable ||
      !current.nextCursor ||
      inFlightAppendRef.current ||
      inFlightFirstPageRef.current
    ) {
      return;
    }
    await executeQuery(
      scanID,
      currentPathRef.current,
      metricRef.current,
      current.nextCursor,
      true
    );
  }, [scanID, executeQuery]);

  const dismissError = useCallback(() => {
    setErrorState(null);
    const current = resultStateRef.current;
    if (!scanID || !current || current.scanID !== scanID) {
      return;
    }
    const pathDrifted = currentPathRef.current !== current.appliedPath;
    const metricDrifted = metricRef.current !== current.appliedMetric;
    if (!pathDrifted && !metricDrifted) {
      return;
    }
    suppressNextAutoFetchRef.current = true;
    if (pathDrifted) {
      setPathState((prev) => ({
        scanID,
        path: current.appliedPath,
        navVersion: prev.scanID === scanID ? prev.navVersion : 0,
      }));
    }
    if (metricDrifted) {
      setMetricState(current.appliedMetric);
    }
  }, [scanID]);

  const queryMatchesApplied = Boolean(
    scopedResult &&
      scopedResult.appliedPath === currentPath &&
      scopedResult.appliedMetric === metric
  );
  const canLoadMore = Boolean(
    scopedResult &&
      scopedResult.moreAvailable &&
      scopedResult.nextCursor &&
      !isActiveStatus(scanStatus) &&
      queryMatchesApplied
  );

  const resultSummary = scopedResult
    ? {
        scanID: scopedResult.scanID,
        appliedPath: scopedResult.appliedPath,
        appliedMetric: scopedResult.appliedMetric,
        rootPath: scopedResult.rootPath,
        status: scopedResult.status,
        partial: scopedResult.partial,
        dedupState: scopedResult.dedupState,
        directory: scopedResult.directory,
        totalRetainedChildren: scopedResult.totalRetainedChildren,
        nextCursor: scopedResult.nextCursor,
        moreAvailable: scopedResult.moreAvailable,
        directoryIndexTruncated: scopedResult.directoryIndexTruncated,
      }
    : null;

  return {
    currentPath,
    metric,
    appliedMetric: scopedResult ? scopedResult.appliedMetric : metric,
    result: resultSummary,
    ancestors: scopedResult ? scopedResult.ancestors : EMPTY_ANCESTORS,
    children: scopedResult ? scopedResult.children : EMPTY_CHILDREN,
    loading,
    loadingMore,
    hasLoaded: scopedResult !== null,
    canLoadMore,
    error: scopedError,
    setMetric,
    navigateTo,
    navigateUp,
    loadFirstPage,
    loadMore,
    dismissError,
  };
}
