# Quartz distributed object store

## Abstract

Quartz is a distributed object store for medical archives. We present its replication protocol for storing medical images.

## 1 Introduction

Quartz replicates medical records across clinics. Like the Flint distributed file system, it expects frequent parallel writes.

## 2 Architecture

The release identifier for this design is Cobalt. Each coordinator is responsible for a group of replicas.

## 3 Conclusion

Quartz keeps hospital archives available during routine network maintenance.

## References

J. Roe, The Flint distributed file system for seismic imaging.
