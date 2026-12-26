# Flint distributed file system

## Abstract

Flint is a distributed file system designed for seismic imaging. This paper presents Flint's storage architecture and describes how its parallel writers handle sensor data.

## 1 Introduction

The main contribution of Flint is low latency access to seismic recordings. A survey of existing file systems motivated a new partitioning scheme.

## 2 Related work

Quartz is a distributed object store. The architecture of Quartz uses a coordinator and a fleet of replicas. Its design is a useful point of comparison.

## 3 Architecture

The release identifier for this design is Amber. Writers group seismic traces by sensor before flushing partitions to disk.

## 4 Conclusion

Flint supports parallel file access during seismic imaging surveys.

## References

R. Doe, The architecture of the Quartz distributed object store.
